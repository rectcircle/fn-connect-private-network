package cftcp

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"golang.org/x/sys/unix"
)

const (
	pinDirectory     = "/sys/fs/bpf/fncpn"
	runtimeDirectory = "/run/fncpn-ebpf"
	appliedFile      = runtimeDirectory + "/applied.json"
	pressureFile     = runtimeDirectory + "/events/pressure"
	pressureLifetime = 3 * time.Second
)

type baseline struct{ Window, Rate uint32 }

// Hash-derived pin names avoid opening maps belonging to another build.
var objectGeneration = fmt.Sprintf("%x", sha256.Sum256(object))

func appliedGeneration() string { return objectGeneration }

func generationDirectory() string { return filepath.Join(pinDirectory, appliedGeneration()) }

type appliedPolicy struct {
	Generation string                      `json:"generation"`
	TCP        model.CloudflareTCPSettings `json:"tcp"`
}

func AppliedSettings() (model.CloudflareTCPSettings, error) {
	settings, err := installedSettings()
	if err != nil {
		return settings, err
	}
	if _, err := os.Stat(filepath.Join(generationDirectory(), "link")); err != nil {
		return model.CloudflareTCPSettings{}, err
	}
	return settings, nil
}

// ManualLoadState is a read-only check for the web administration process.
func ManualLoadState() string {
	_, err := installedSettings()
	if os.IsNotExist(err) {
		return "not-loaded"
	}
	if err != nil {
		return "unavailable"
	}
	return "loaded"
}

// BootLoadEnabled reports the administrator's systemd enablement.
func BootLoadEnabled() bool {
	_, err := os.Lstat("/etc/systemd/system/multi-user.target.wants/fncpn-ebpf-load.service")
	return err == nil
}

func installedSettings() (model.CloudflareTCPSettings, error) {
	var applied appliedPolicy
	if err := readBoundedJSON(appliedFile, &applied); err != nil {
		return model.CloudflareTCPSettings{}, err
	}
	if applied.Generation != appliedGeneration() || applied.TCP.Algorithm != "fncpn" {
		return model.CloudflareTCPSettings{}, errors.New("reload the optional TCP algorithm after upgrading")
	}
	algorithms, err := os.ReadFile("/proc/sys/net/ipv4/tcp_available_congestion_control")
	if err != nil {
		return model.CloudflareTCPSettings{}, err
	}
	if !slices.Contains(strings.Fields(string(algorithms)), "fncpn_cf") {
		return model.CloudflareTCPSettings{}, errors.New("optional TCP algorithm is not registered")
	}
	return applied.TCP, applied.TCP.Validate()
}

func LoadManual(settings model.CloudflareTCPSettings) error {
	if _, err := AppliedSettings(); err == nil {
		return nil
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(pinDirectory), &fs); err != nil || fs.Type != unix.BPF_FS_MAGIC {
		return errors.New("bpffs must be mounted at /sys/fs/bpf")
	}
	if err := os.MkdirAll(pinDirectory, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(runtimeDirectory, 0755); err != nil {
		return err
	}
	if err := os.Chmod(runtimeDirectory, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pressureFile), 0700); err != nil {
		return err
	}
	dir := generationDirectory()
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("prepare FnCPN pins (unload the existing algorithm first): %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()
	settings.Algorithm = "fncpn"
	c := &Controller{}
	defer c.Close()
	if err := c.Configure(settings); err != nil {
		return err
	}
	for _, name := range []string{"policy", "pressure_deadline"} {
		if err := c.collection.Maps[name].Pin(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if err := c.link.Pin(filepath.Join(dir, "link")); err != nil {
		return err
	}
	if err := writeJSON(appliedFile, appliedPolicy{appliedGeneration(), settings.WithDefaults()}); err != nil {
		return err
	}
	success = true
	return nil
}

func ApplyManual(settings model.CloudflareTCPSettings) error {
	previous, err := AppliedSettings()
	if err != nil {
		return err
	}
	settings = settings.WithDefaults()
	settings.Algorithm = "fncpn"
	if err := settings.Validate(); err != nil {
		return err
	}
	m, err := ebpf.LoadPinnedMap(filepath.Join(generationDirectory(), "policy"), nil)
	if err != nil {
		return err
	}
	defer m.Close()
	if err := m.Update(uint32(0), baseline{uint32(settings.WindowBytes), uint32(settings.PacingBPS)}, ebpf.UpdateAny); err != nil {
		return err
	}
	if err := writeJSON(appliedFile, appliedPolicy{appliedGeneration(), settings}); err != nil {
		return errors.Join(err, m.Update(uint32(0), baseline{uint32(previous.WindowBytes), uint32(previous.PacingBPS)}, ebpf.UpdateAny))
	}
	return nil
}

func UnloadManual() error {
	files, err := os.ReadDir(pinDirectory)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range files {
		if !entry.IsDir() || len(entry.Name()) != len(objectGeneration) ||
			strings.Trim(entry.Name(), "0123456789abcdef") != "" {
			continue
		}
		pin := filepath.Join(pinDirectory, entry.Name(), "link")
		if attached, err := link.LoadPinnedLink(pin, nil); err == nil {
			err = attached.Unpin()
			closeErr := attached.Close()
			if err != nil || closeErr != nil {
				return errors.Join(err, closeErr)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.RemoveAll(filepath.Dir(pin)); err != nil {
			return err
		}
	}
	for _, path := range []string{appliedFile, pressureFile} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func monotonicTime() (uint64, error) {
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &now); err != nil {
		return 0, err
	}
	return uint64(now.Nano()), nil
}

type pressureSample struct {
	High bool   `json:"high"`
	At   uint64 `json:"at"`
}

func (sample pressureSample) deadline(now uint64) uint64 {
	if sample.High && sample.At <= now && now-sample.At < uint64(pressureLifetime) {
		return sample.At + uint64(pressureLifetime)
	}
	return 0
}

func PublishPressure(high bool) error {
	now, err := monotonicTime()
	if err != nil {
		return err
	}
	return writeJSON(pressureFile, pressureSample{high, now})
}

func SyncPressure() error {
	if _, err := AppliedSettings(); err != nil {
		return err
	}
	var sample pressureSample
	if err := readBoundedJSON(pressureFile, &sample); err != nil {
		return err
	}
	now, err := monotonicTime()
	if err != nil {
		return err
	}
	m, err := ebpf.LoadPinnedMap(filepath.Join(generationDirectory(), "pressure_deadline"), nil)
	if err != nil {
		return err
	}
	defer m.Close()
	return m.Update(uint32(0), sample.deadline(now), ebpf.UpdateAny)
}

func ReadManualSettings(path string) (model.CloudflareTCPSettings, error) {
	var file struct {
		State struct {
			Settings model.ServerSettings `json:"settings"`
		} `json:"state"`
	}
	err := readBoundedJSON(path, &file)
	return file.State.Settings.Cloudflare.TCP.WithDefaults(), err
}

func readBoundedJSON(path string, value any) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	const maxSize = 4 << 20
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return errors.New("invalid FnCPN eBPF configuration file")
	}
	body, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return err
	}
	if len(body) > maxSize {
		return errors.New("FnCPN eBPF configuration file too large")
	}
	return json.Unmarshal(body, value)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if path == pressureFile {
		directory = runtimeDirectory // publish only the final rename into the watched directory
	}
	file, err := os.CreateTemp(directory, ".fncpn-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil && path == appliedFile {
		err = file.Chmod(0644)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

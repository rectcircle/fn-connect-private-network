//go:build ios

package iosui

/*
#include <stdlib.h>
int fncpn_ui_provider_active(void);
int fncpn_ui_entry_metered(void);
char *fncpn_ui_shared_settings_directory(void);
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/clienthost"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	iosvpn "github.com/rectcircle/fn-connect-private-network/internal/platform/ios"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"unsafe"
)

var entryCore struct {
	sync.Mutex
	host      *clienthost.Host
	directory string
}

func entryRequest(method string, params any) bool {
	if client.IsEntryOperation(method) {
		return true
	}
	if method != "measurement-preview" {
		return false
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return false
	}
	var p struct {
		Kind string `json:"kind"`
	}
	return json.Unmarshal(raw, &p) == nil && p.Kind == "entry"
}
func providerActive() (bool, error) {
	n := int(C.fncpn_ui_provider_active())
	if n == 2 {
		return false, errors.New("VPN provider is changing state; retry shortly")
	}
	if n < 0 {
		return false, errors.New("cannot inspect VPN provider state")
	}
	return n == 1, nil
}
func applicationEntryHost() (*clienthost.Host, error) {
	entryCore.Lock()
	defer entryCore.Unlock()
	if entryCore.host != nil {
		return entryCore.host, nil
	}
	path := C.fncpn_ui_shared_settings_directory()
	if path == nil {
		return nil, errors.New("shared entry settings unavailable")
	}
	defer C.free(unsafe.Pointer(path))
	directory := C.GoString(path)
	writer, err := logging.Open(filepath.Join(directory, "entry-logs/client.log"), 2<<20, 2)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			writer.Close()
		}
	}()
	logger := slog.New(slog.NewJSONHandler(writer, &slog.HandlerOptions{ReplaceAttr: logging.RedactAttr})).With("platform", "ios-entry-app")
	network := iosvpn.NewNetwork()
	engine := iosvpn.NewUserspaceEngine()
	manager, err := client.NewManager(client.ManagerOptions{Store: client.SharedEntrySettingsStore(directory), Logger: logger, Privileged: engine, Bridge: &client.RelayBridge{Logger: logger}, Probe: network, Monitor: network, Discoverer: client.DiscoveryClient{}, MeteredNetwork: func() bool { return C.fncpn_ui_entry_metered() != 0 }, Remote: func(string, []client.Cookie, func([]client.Cookie) error) (client.RemoteService, error) {
		return nil, errors.New("entry-only core cannot access NAS credentials")
	}})
	if err != nil {
		return nil, err
	}
	host, err := clienthost.New(manager)
	if err == nil {
		err = host.StartCommands(context.Background())
	}
	if err != nil {
		return nil, err
	}
	entryCore.host = host
	entryCore.directory = directory
	keep = true
	return host, nil
}

// Entry measurements live in the app, so include their bounded log in the
// existing local log view/export even when the provider has never run.
func copyApplicationEntryLog(target string) error {
	path := C.fncpn_ui_shared_settings_directory()
	if path == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(path))
	source := filepath.Join(C.GoString(path), "entry-logs/client.log")
	f, err := os.Open(source)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("invalid entry log")
	}
	data, err := io.ReadAll(io.LimitReader(f, 2<<20))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(target, "client.log.entry"), data, 0600)
}

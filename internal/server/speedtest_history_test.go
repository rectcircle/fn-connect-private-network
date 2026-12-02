//go:build !windows

package server

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// This opt-in integration test compiles the unmodified released RemoteClient
// APIs against the candidate server, then upgrades their original client/server
// files. Real OS WireGuard, installers and sleep/roaming remain release acceptance.
func TestReleasedClientsAcceptExtendedPrivateAPI(t *testing.T) {
	if os.Getenv("FNCPN_TEST_HISTORY") != "1" {
		t.Skip("set FNCPN_TEST_HISTORY=1 to compile historical clients")
	}
	s, d := speedFixture(t)
	s.store.network = testNetwork{}
	if err := s.store.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	gatewayHandler := NewHTTPHandler(s.store, s)
	var handlerMu sync.Mutex
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerMu.Lock()
		defer handlerMu.Unlock()
		if r.URL.Path == "/__compat/change" {
			suffix := "history.fncpn"
			if gatewayHandler.Snapshot().Settings.DNSSuffix == suffix {
				suffix = "other.fncpn"
			}
			if _, err := gatewayHandler.UpdateNetworks(r.Context(), NetworkUpdate{DNSSuffix: &suffix}); err != nil {
				http.Error(w, err.Error(), 500)
			}
			return
		}
		if r.URL.Path == "/__compat/restart" {
			restored, err := OpenService(gatewayHandler.store.dir, testNetwork{}, nil)
			if err == nil {
				err = restored.Reconcile(r.Context())
			}
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			private := &PrivateAPIService{store: restored, masterKey: s.masterKey, endpoints: s.endpoints}
			gatewayHandler = NewHTTPHandler(restored, private)
			return
		}
		if r.URL.Path == "/__compat/revoke" {
			state := gatewayHandler.Snapshot()
			for i := range state.Devices {
				if state.Devices[i].ID == r.URL.Query().Get("id") {
					state.Devices[i].Enabled = false
				}
			}
			gatewayHandler.operation.Lock()
			err := gatewayHandler.commit(r.Context(), state)
			gatewayHandler.operation.Unlock()
			if err != nil {
				http.Error(w, err.Error(), 500)
			}
			return
		}
		// The fixture has no daemon loop. Historical builds can take longer
		// than the live network snapshot's validity window.
		if !gatewayHandler.snapshot().network.Fresh {
			if err := gatewayHandler.Reconcile(r.Context()); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		r.Header.Set("X-Trim-Userid", "compatibility-test")
		r.Header.Set("X-Trim-Isadmin", "true")
		gatewayHandler.ServeHTTP(w, r)
	}))
	defer gateway.Close()
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatal(err)
	}
	tagsCmd := exec.Command("git", "tag", "--list", "v1.*", "--sort=version:refname")
	tagsCmd.Dir = string(bytes.TrimSpace(root))
	tags, err := tagsCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	formal := regexp.MustCompile(`^v1\.[0-9]+\.[0-9]+$`)
	count := 0
	for _, tag := range strings.Fields(string(tags)) {
		if !formal.MatchString(tag) || version.Check(strings.TrimPrefix(tag, "v"), version.Current) != nil {
			continue
		}
		count++
		t.Run(tag, func(t *testing.T) {
			command := exec.Command("git", "archive", tag)
			command.Dir = string(bytes.TrimSpace(root))
			archive, err := command.Output()
			if err != nil {
				t.Fatal("historical source unavailable", err)
			}
			directory := t.TempDir()
			reader := tar.NewReader(bytes.NewReader(archive))
			for {
				entry, err := reader.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(directory, entry.Name)
				if entry.Typeflag == tar.TypeDir {
					if err := os.MkdirAll(path, 0755); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if entry.Typeflag != tar.TypeReg {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(reader)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			testSource := `package client
import("context";"os";"reflect";"testing";"net/http";"path/filepath")
func TestCandidatePrivateAPICompatibility(t *testing.T){
 remote,err:=NewRemoteClient(os.Getenv("FNCPN_CANDIDATE_URL"),nil,nil,nil);if err!=nil{t.Fatal(err)}
 if _,err:=remote.Bootstrap(context.Background());err!=nil{t.Fatal(err)}
 ctx:=context.Background()
 cfg,err:=remote.Configuration(ctx,os.Getenv("FNCPN_CANDIDATE_DEVICE"));if err!=nil || cfg.ServerPublicKey=="" || cfg.ClientAddress=="" {t.Fatal(cfg,err)}
 watch,err:=remote.WatchConfiguration(ctx,cfg.DeviceID,"");if err!=nil || watch.Cursor=="" {t.Fatal(watch,err)}
 for _,action:=range []string{"change","restart"} {
  response,err:=http.Post(os.Getenv("FNCPN_CANDIDATE_URL")+"/__compat/"+action,"application/json",nil);if err!=nil {t.Fatal(err)};response.Body.Close();if response.StatusCode!=200 {t.Fatal(response.Status)}
  if err:=remote.CheckVersion(ctx);err!=nil {t.Fatal(err)}
  after,err:=remote.Configuration(ctx,cfg.DeviceID);if err!=nil || after.DeviceID!=cfg.DeviceID || after.ClientAddress!=cfg.ClientAddress || after.ServerPublicKey!=cfg.ServerPublicKey {t.Fatal(after,err)}
 }
 changed,err:=remote.WatchConfiguration(ctx,cfg.DeviceID,watch.Cursor);if err!=nil || changed.Cursor==watch.Cursor {t.Fatal(changed,err)}
 registered,err:=remote.RegisterDevice(ctx,"history-matrix",os.Getenv("FNCPN_CANDIDATE_REGISTRATION_KEY"));if err!=nil || registered.Device.ID=="" {t.Fatal(registered,err)}
 request,_:=http.NewRequest("POST",os.Getenv("FNCPN_CANDIDATE_URL")+"/__compat/revoke?id="+registered.Device.ID,nil)
 response,err:=http.DefaultClient.Do(request);if err!=nil {t.Fatal(err)};response.Body.Close();if response.StatusCode!=200 {t.Fatal(response.Status)}
 if _,err:=remote.Configuration(ctx,registered.Device.ID);err==nil {t.Fatal("revoked device accepted")}
 originalStore:=configuredManagerStore(t)
 data,err:=os.ReadFile(originalStore.path);if err!=nil {t.Fatal(err)}
 if err=os.WriteFile(filepath.Join(os.Getenv("FNCPN_HISTORY_OUTPUT"),"client.json"),data,0600);err!=nil {t.Fatal(err)}
 method:=reflect.ValueOf(remote).MethodByName("PrivateAPIConfiguration");if !method.IsValid(){method=reflect.ValueOf(remote).MethodByName("LocalProbeConfiguration")}
 if !method.IsValid(){t.Fatal("released configuration method missing")}
 result:=method.Call([]reflect.Value{reflect.ValueOf(context.Background()),reflect.ValueOf(os.Getenv("FNCPN_CANDIDATE_DEVICE"))})
 if !result[1].IsNil(){t.Fatal(result[1].Interface())}
 configuration:=result[0];if configuration.FieldByName("Key").String()=="" || configuration.FieldByName("Endpoints").Len()==0{t.Fatal("historical fields were lost")}
}`
			if err := os.WriteFile(filepath.Join(directory, "internal/client/candidate_compatibility_test.go"), []byte(testSource), 0600); err != nil {
				t.Fatal(err)
			}
			serverExport := `package server
import("context";"os";"path/filepath";"testing")
func TestExportCandidateServerState(t *testing.T){
 service,err:=OpenService(filepath.Join(os.Getenv("FNCPN_HISTORY_OUTPUT"),"server"),testNetwork{},nil);if err!=nil{t.Fatal(err)}
 if _,_,err=service.RegisterDevice(context.Background(),"history-device",testPublicKey(67));err!=nil{t.Fatal(err)}
}`
			if err := os.WriteFile(filepath.Join(directory, "internal/server/candidate_export_test.go"), []byte(serverExport), 0600); err != nil {
				t.Fatal(err)
			}
			run := exec.CommandContext(t.Context(), "go", "test", "./internal/client", "./internal/server", "-run", "^(TestCandidatePrivateAPICompatibility|TestExportCandidateServerState)$", "-count=1")
			run.Dir = directory
			outputDir := t.TempDir()
			run.Env = append(os.Environ(), "FNCPN_HISTORY_OUTPUT="+outputDir, "FNCPN_CANDIDATE_REGISTRATION_KEY="+testPublicKey(byte(count+20)), "FNCPN_CANDIDATE_URL="+gateway.URL, "FNCPN_CANDIDATE_DEVICE="+d.ID)
			if output, err := run.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, output)
			}
			serverDir := filepath.Join(outputDir, "server")
			originalState, err := os.ReadFile(filepath.Join(serverDir, stateFileName))
			if err != nil {
				t.Fatal(err)
			}
			var oldState stateDocument
			if err = json.Unmarshal(originalState, &oldState); err != nil {
				t.Fatal(err)
			}
			upgradedService, err := OpenService(serverDir, testNetwork{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			state := upgradedService.Snapshot()
			if state.Settings.OverlayCIDR != oldState.State.Settings.OverlayCIDR || state.Settings.ListenPort != oldState.State.Settings.ListenPort || len(state.Devices) != len(oldState.State.Devices) {
				t.Fatal("historical server upgrade lost configuration")
			}
			for i, device := range state.Devices {
				previous := oldState.State.Devices[i]
				if device.ID != previous.ID || device.PublicKey != previous.PublicKey || device.OverlayAddress != previous.OverlayAddress || device.Enabled != previous.Enabled {
					t.Fatal("historical server upgrade lost device identity")
				}
			}
			if oldState.Version != stateVersion {
				backup, err := os.ReadFile(filepath.Join(serverDir, fmt.Sprintf("state.schema-%d.backup.json", oldState.Version)))
				if err != nil || !bytes.Equal(backup, originalState) {
					t.Fatal("historical server backup mismatch", err)
				}
			}

			raw, err := os.ReadFile(filepath.Join(outputDir, "client.json"))
			if err != nil {
				t.Fatal(err)
			}
			var before client.LocalConfig
			if err = json.Unmarshal(raw, &before); err != nil {
				t.Fatal(err)
			}
			currentStore := client.NewConfigStore(filepath.Join(outputDir, "client.json"), nil)
			upgraded, err := currentStore.Load()
			if err != nil {
				t.Fatal(err)
			}
			if upgraded.FNID != before.FNID || upgraded.DeviceID != before.DeviceID || upgraded.PublicKey != before.PublicKey || upgraded.AutoConnect != before.AutoConnect {
				t.Fatal("historical upgrade lost identity/intent")
			}
			if upgraded.Version != before.Version {
				backup, err := os.ReadFile(fmt.Sprintf("%s.schema-%d.backup", filepath.Join(outputDir, "client.json"), before.Version))
				if err != nil || !bytes.Equal(raw, backup) {
					t.Fatal("historical backup mismatch", err)
				}
			}
		})
	}
	if count == 0 {
		t.Fatal("no historical formal tags available")
	}
}

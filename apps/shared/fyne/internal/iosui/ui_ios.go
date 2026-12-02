//go:build ios

package iosui

/*
#include <stdlib.h>
char *fncpn_ui_call(const char *request, int allow_start);
int fncpn_ui_simulator(void);
char *fncpn_ui_shared_settings_directory(void);
void fncpn_ui_open(const char *url, int embedded);
void fncpn_ui_share(const char *text);
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"time"
	"unsafe"

	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
)

func Simulator() bool { return C.fncpn_ui_simulator() != 0 }

func Call(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if method == "watch-client-status" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if Simulator() {
		return simulatorCall(ctx, method, params, result)
	}

	if entryRequest(method, params) {
		active, err := providerActive()
		if err != nil {
			return err
		}
		if !active {
			host, err := applicationEntryHost()
			if err != nil {
				return err
			}
			return host.Call(ctx, method, params, result)
		}
	}
	if method == client.MethodLinkSettings || method == client.MethodSetLinkSettings {
		active, providerErr := providerActive()
		if providerErr != nil {
			return providerErr
		}
		if active {
			return providerCall(ctx, method, params, result, false)
		}
		directory := C.fncpn_ui_shared_settings_directory()
		if directory == nil {
			return errors.New("shared settings directory unavailable")
		}
		defer C.free(unsafe.Pointer(directory))
		store := client.SharedLinkSettingsStore(C.GoString(directory))
		var value client.LinkSettings
		var err error
		if method == client.MethodLinkSettings {
			value, err = store.LinkSettings(ctx)
		} else {
			raw, e := json.Marshal(params)
			if e != nil {
				return e
			}
			if e = json.Unmarshal(raw, &value); e != nil {
				return e
			}
			value, err = store.SetLinkSettings(ctx, value)
		}
		if err != nil {
			return err
		}
		if result == nil {
			return nil
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, result)
	}
	return providerCall(ctx, method, params, result, !entryRequest(method, params))
}

func providerCall(ctx context.Context, method string, params, result any, allowStart bool) error {
	request, err := ipc.NewRequest("ios-ui", method, params)
	if err != nil {
		return err
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if len(data) > ipc.MaxFrameSize {
		return errors.New("message too large")
	}
	input := C.CString(string(data))
	defer C.free(unsafe.Pointer(input))
	wake := C.int(0)
	if allowStart {
		wake = 1
	}
	output := C.fncpn_ui_call(input, wake)
	if output == nil {
		return errors.New("VPN provider unavailable")
	}
	defer C.free(unsafe.Pointer(output))
	if err = ctx.Err(); err != nil {
		return err
	}
	var response ipc.Response
	if err = json.Unmarshal([]byte(C.GoString(output)), &response); err != nil {
		return err
	}
	if response.Version != ipc.ProtocolVersion || response.ID != request.ID {
		return errors.New("iOS local protocol mismatch")
	}
	if !response.OK {
		if response.Error != nil {
			return response.Error
		}
		return errors.New("VPN request failed")
	}
	if result != nil {
		if err := json.Unmarshal(response.Result, result); err != nil {
			return err
		}
	}
	if method == "status" || method == "watch-client-status" {
		scheduleLogSync()
	}
	return nil
}
func Open(url string, embedded bool) error {
	if Simulator() && embedded {
		if err := simulatorBrowserAllowed(url); err != nil {
			return err
		}
	}
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	var flag C.int
	if embedded {
		flag = 1
	}
	C.fncpn_ui_open(c, flag)
	return nil
}
func Share(text string) error {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.fncpn_ui_share(c)
	return nil
}

func Stream(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) error {
	if Simulator() {
		return simulatorStream(ctx, method, params, receive)
	}
	if client.IsEntryOperation(method) {
		active, err := providerActive()
		if err != nil {
			return err
		}
		if !active {
			host, err := applicationEntryHost()
			if err != nil {
				return err
			}
			return host.Stream(ctx, method, params, receive)
		}
	}
	var endpoint ipc.NativeEndpoint
	if err := providerCall(ctx, "native-transport", nil, &endpoint, !client.IsEntryOperation(method)); err != nil {
		return err
	}
	return ipc.StreamNative(ctx, endpoint, method, params, receive)
}

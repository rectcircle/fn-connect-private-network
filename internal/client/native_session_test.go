package client

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func TestNativeSessionLoginAndLongTokenRecovery(t *testing.T) {
	secret := base64.StdEncoding.EncodeToString([]byte("native-session-secret"))
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		switch connections.Add(1) {
		case 1:
			request := nativeTestRequest(t, r.Context(), connection, "")
			if request["req"] != "user.login" || request["user"] != "admin" ||
				request["password"] != "password-canary" || request["did"] != "stable-device" {
				t.Error("invalid native login request")
			}
			nativeTestResponse(t, r.Context(), connection, request, map[string]any{
				"result": "succ", "token": "short-one", "longToken": "long-one",
				"secret": secret, "backId": "back-one",
			})
		case 2:
			si := nativeTestRequest(t, r.Context(), connection, "")
			nativeTestResponse(t, r.Context(), connection, si, map[string]any{
				"result": "succ", "si": "si-short",
			})
			request := nativeTestRequest(t, r.Context(), connection, secret)
			if request["req"] != "user.authToken" || request["token"] != "short-one" ||
				request["si"] != "si-short" || request["main"] != true || request["active"] != true {
				t.Error("invalid short-token recovery request")
			}
			nativeTestResponse(t, r.Context(), connection, request, map[string]any{
				"result": "fail", "errno": 65534,
			})
		case 3:
			si := nativeTestRequest(t, r.Context(), connection, "")
			nativeTestResponse(t, r.Context(), connection, si, map[string]any{
				"result": "succ", "si": "si-long",
			})
			request := nativeTestRequest(t, r.Context(), connection, secret)
			if request["req"] != "user.tokenLogin" || request["token"] != "long-one" ||
				request["si"] != "si-long" || request["deviceType"] != "CLI" {
				t.Error("invalid long-token recovery request")
			}
			nativeTestResponse(t, r.Context(), connection, request, map[string]any{
				"result": "succ", "token": "short-two", "backId": "back-two",
			})
		default:
			t.Error("unexpected native connection")
		}
	}))
	defer server.Close()
	target := "ws" + strings.TrimPrefix(server.URL, "http")
	client := NativeSessionClient{Dial: func(ctx context.Context, _, _ string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, target, nil)
	}}
	session, err := client.Login(context.Background(), NativeLogin{
		FNID: "home-nas", Username: "admin", Password: "password-canary",
		DeviceID: "stable-device", DeviceName: "FnCPN Test",
	})
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := client.Recover(context.Background(), session, "FnCPN Test")
	if err != nil {
		t.Fatal(err)
	}
	if connections.Load() != 3 || recovered.Token != "short-two" ||
		recovered.LongToken != "long-one" || recovered.Secret != secret ||
		recovered.BackID != "back-two" {
		t.Fatalf("recovered session did not preserve long-lived fields: %+v", recovered)
	}
}

func TestNativeSessionLoginSurfacesTwoFactorChallenge(t *testing.T) {
	cases := []struct {
		name       string
		challenge  map[string]any
		code       string
		remoteCode string
	}{
		{
			name: "bound secret requires a code",
			challenge: map[string]any{
				"result": "fail", "accessToken": "temporary",
				"isBindTwofaSecret": true, "secureEmail": "a***@example.com",
			},
			remoteCode: "TWO_FACTOR_REQUIRED",
		},
		{
			name: "unbound enforced account without a challenge token",
			challenge: map[string]any{
				"result": "fail", "isTwofaEnforced": true, "secureEmail": "a***@example.com",
			},
			code: "123456", remoteCode: "TWO_FACTOR_SETUP_REQUIRED",
		},
		{
			name: "enforced account has not bound a secret",
			challenge: map[string]any{
				"result": "fail", "accessToken": "temporary",
				"isTwofaEnforced": true, "secureEmail": "a***@example.com",
			},
			remoteCode: "TWO_FACTOR_SETUP_REQUIRED",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connection, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer connection.CloseNow()
				request := nativeTestRequest(t, r.Context(), connection, "")
				nativeTestResponse(t, r.Context(), connection, request, testCase.challenge)
			}))
			defer server.Close()
			_, err := newNativeTestClient("ws"+strings.TrimPrefix(server.URL, "http")).
				Login(context.Background(), NativeLogin{
					FNID: "home-nas", Username: "admin", Password: "password",
					DeviceID: "device", DeviceName: "FnCPN", TwofaCode: testCase.code,
				})
			failure := model.AsError(err)
			if failure == nil || failure.Code != model.ErrorFailedPrecondition ||
				failure.RemoteCode != testCase.remoteCode {
				t.Fatalf("2FA challenge was not surfaced: %v", err)
			}
			if failure.Detail != "a***@example.com" {
				t.Fatalf("2FA challenge detail = %q", failure.Detail)
			}
		})
	}
}

// Verification packet fields follow the fnos-ts-client submitTwofaCode implementation:
// https://github.com/Timandes/fnos-ts-client/blob/main/src/client.ts#L663-L674
func TestNativeSessionLoginSubmitsTwoFactorCode(t *testing.T) {
	secret := base64.StdEncoding.EncodeToString([]byte("twofa-secret"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		request := nativeTestRequest(t, r.Context(), connection, "")
		if request["req"] != "user.login" {
			t.Fatalf("first request = %v", request["req"])
		}
		did := request["did"]
		if did == "" || did == nil {
			t.Fatal("missing generated login device ID")
		}
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{
			"result": "succ", "accessToken": "temporary", "isBindTwofaSecret": true,
		})
		request = nativeTestRequest(t, r.Context(), connection, "")
		if request["req"] != "util.getSI" {
			t.Fatalf("expected session integrity request, got %v", request["req"])
		}
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{"result": "succ", "si": "twofa-si"})
		request = nativeTestRequest(t, r.Context(), connection, "")
		if request["req"] != "user.2fa.loginVerify" || request["accessToken"] != "temporary" ||
			request["code"] != "123456" || request["isTrustedDevice"] != true || request["trustDevice"] != nil ||
			request["did"] != did || request["deviceName"] != "FnCPN" || request["deviceType"] != "CLI" ||
			request["stay"] != float64(1) || request["si"] != "twofa-si" {
			t.Fatalf("invalid two-factor request: %+v", request)
		}
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{
			"result": "succ", "token": "short-one", "longToken": "long-one",
			"secret": secret, "backId": "back-one",
		})
	}))
	defer server.Close()
	session, err := newNativeTestClient("ws"+strings.TrimPrefix(server.URL, "http")).
		Login(context.Background(), NativeLogin{
			FNID: "home-nas", Username: "admin", Password: "password",
			DeviceName: "FnCPN",
			TwofaCode:  "123456", TrustDevice: true,
		})
	if err != nil {
		t.Fatal(err)
	}
	if session.Token != "short-one" || session.LongToken != "long-one" || session.Secret != secret {
		t.Fatalf("two-factor session = %+v", session)
	}
}

func TestNativeSessionLoginRejectsInvalidTwoFactorCode(t *testing.T) {
	for _, test := range []struct {
		name       string
		errno      int
		code       model.ErrorCode
		remoteCode string
	}{
		{"invalid code", 135168, model.ErrorFailedPrecondition, "TWO_FACTOR_CODE_INVALID"},
		{"other rejection", 65535, model.ErrorProtocol, "65535"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				connection, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer connection.CloseNow()
				request := nativeTestRequest(t, r.Context(), connection, "")
				nativeTestResponse(t, r.Context(), connection, request, map[string]any{
					"result": "succ", "accessToken": "temporary", "isBindTwofaSecret": true, "si": "challenge-si",
				})
				request = nativeTestRequest(t, r.Context(), connection, "")
				if request["req"] != "user.2fa.loginVerify" || request["si"] != "challenge-si" {
					t.Fatalf("invalid verification method or challenge binding: %v", request["req"])
				}
				nativeTestResponse(t, r.Context(), connection, request, map[string]any{
					"result": "fail", "errno": test.errno, "errmsg": "verification rejected",
				})
			}))
			defer server.Close()
			_, err := newNativeTestClient("ws"+strings.TrimPrefix(server.URL, "http")).Login(
				context.Background(), NativeLogin{
					FNID: "home-nas", Username: "admin", Password: "password", DeviceID: "device",
					DeviceName: "FnCPN", TwofaCode: "000000",
				})
			failure := model.AsError(err)
			if failure == nil || failure.Code != test.code || failure.RemoteCode != test.remoteCode {
				t.Fatalf("verification failure classification = %v", err)
			}
			if !strings.Contains(failure.Detail, "verification rejected") || !strings.Contains(failure.Detail, "fnOS errno") {
				t.Fatalf("server rejection reason was lost: %q", failure.Detail)
			}
		})
	}
}

func TestNativeSessionLoginRejectsNonNumericTwoFactorCode(t *testing.T) {
	_, err := newNativeTestClient("ws://127.0.0.1:1").Login(
		context.Background(), NativeLogin{
			FNID: "home-nas", Username: "admin", Password: "password", TwofaCode: "12a456",
		},
	)
	if model.AsError(err) == nil ||
		model.AsError(err).Code != model.ErrorInvalidArgument {
		t.Fatalf("non-numeric two-factor code error = %v", err)
	}
}

func TestNativeSessionDialReportsAccessCodeChallenge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("x-trim-safe-code-challenge", "1")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("access code required"))
	}))
	defer server.Close()
	target := "ws" + strings.TrimPrefix(server.URL, "http")
	_, err := newNativeTestClient(target).Login(context.Background(), NativeLogin{
		FNID: "home-nas", Username: "admin", Password: "password",
	})
	failure := model.AsError(err)
	if failure == nil || failure.Code != model.ErrorFailedPrecondition ||
		failure.RemoteCode != "ACCESS_CODE_REQUIRED" {
		t.Fatalf("access-code challenge was not surfaced: %v", err)
	}
}

func TestNativeSessionDialCarriesStoredAccessCodeCookie(t *testing.T) {
	store := NewConfigStore(filepath.Join(t.TempDir(), "config.json"), newMemorySecretStore())
	if err := store.SaveAccessCodeCookie("home-nas", Cookie{
		Name: accessCodeCookieName, Value: "gateway-session",
		Domain: "home-nas.fnos.net", Path: "/", Secure: true, HostOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		request := nativeTestRequest(t, r.Context(), connection, "")
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{
			"result": "succ", "token": "short-one", "longToken": "long-one",
			"secret": base64.StdEncoding.EncodeToString([]byte("access-cookie-secret")),
		})
	}))
	defer server.Close()
	var dialedCookie string
	client := NativeSessionClient{
		Dial: func(ctx context.Context, _, cookieHeader string) (*websocket.Conn, *http.Response, error) {
			dialedCookie = cookieHeader
			return websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		},
		CookieHeader: gatewayCookieHeaderForStore(store),
	}
	if _, err := client.Login(context.Background(), NativeLogin{
		FNID: "home-nas", Username: "admin", Password: "password", DeviceID: "device",
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dialedCookie, accessCodeCookieName+"=gateway-session") {
		t.Fatalf("access-code cookie was not offered to the gateway: %q", dialedCookie)
	}
}

func newNativeTestClient(target string) NativeSessionClient {
	return NativeSessionClient{Dial: func(ctx context.Context, _, _ string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, target, nil)
	}}
}

func TestAdminWebLoginReturnsIsolatedToken(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _ := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKey}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		request := nativeTestRequest(t, r.Context(), connection, "")
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{
			"result": "succ", "pub": publicPEM, "si": "web-si",
		})
		_, payload, err := connection.Read(r.Context())
		if err != nil {
			t.Fatal(err)
		}
		var frame map[string]any
		if json.Unmarshal(payload, &frame) != nil || frame["req"] != "encrypted" ||
			frame["iv"] == "" || frame["rsa"] == "" || frame["aes"] == "" {
			t.Fatalf("encrypted login frame = %+v", frame)
		}
		encryptedKey, _ := base64.StdEncoding.DecodeString(frame["rsa"].(string))
		key, err := rsa.DecryptPKCS1v15(rand.Reader, privateKey, encryptedKey)
		if err != nil {
			t.Error(err)
			return
		}
		iv, _ := base64.StdEncoding.DecodeString(frame["iv"].(string))
		secret, err := aesCBCEncrypt(key, iv, []byte("web-only-secret\x00\xff\x80"))
		if err != nil {
			t.Error(err)
			return
		}
		response, _ := json.Marshal(map[string]any{
			"result": "succ", "token": "web-token", "backId": "web-back-id", "longToken": "web-long", "secret": secret,
		})
		if err := connection.Write(r.Context(), websocket.MessageText, response); err != nil {
			t.Fatal(err)
		}
	}))
	defer server.Close()
	target := "ws" + strings.TrimPrefix(server.URL, "http")
	session, err := newNativeTestClient(target).WebLogin(context.Background(), NativeLogin{
		FNID: "home-nas", Username: "admin", Password: "password",
		DeviceID: "web-device", DeviceName: "FnCPN Test",
	})
	if err != nil || session.Token != "web-token" || session.DeviceID != "web-device" || session.LongToken != "web-long" || session.Secret != base64.StdEncoding.EncodeToString([]byte("web-only-secret\x00\xff\x80")) {
		t.Fatalf("Web session = %+v, error = %v", session, err)
	}
}

func TestAdminWebLoginCompletesBrowserTwoFactorChallenge(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _ := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicKey}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		request := nativeTestRequest(t, r.Context(), connection, "")
		nativeTestResponse(t, r.Context(), connection, request, map[string]any{
			"result": "succ", "pub": publicPEM, "si": "web-si",
		})
		_, payload, err := connection.Read(r.Context())
		if err != nil {
			t.Fatal(err)
		}
		var frame map[string]any
		if json.Unmarshal(payload, &frame) != nil || frame["req"] != "encrypted" ||
			frame["iv"] == "" || frame["rsa"] == "" || frame["aes"] == "" {
			t.Fatalf("encrypted login frame = %+v", frame)
		}
		response, _ := json.Marshal(map[string]any{
			"result": "succ", "accessToken": "web-challenge", "si": "web-twofa-si",
		})
		if err := connection.Write(r.Context(), websocket.MessageText, response); err != nil {
			t.Fatal(err)
		}
		verify := nativeTestRequest(t, r.Context(), connection, "")
		if verify["req"] != "user.2fa.loginVerify" || verify["code"] != "012345" ||
			verify["accessToken"] != "web-challenge" || verify["did"] != "web-device" ||
			verify["deviceType"] != "Browser" || verify["si"] != "web-twofa-si" || verify["isTrustedDevice"] != true {
			t.Error("management two-factor verification did not preserve Browser identity and supplied factors")
		}
		nativeTestResponse(t, r.Context(), connection, verify, map[string]any{"result": "succ", "token": "web-token"})

	}))
	defer server.Close()
	target := "ws" + strings.TrimPrefix(server.URL, "http")
	session, err := newNativeTestClient(target).WebLogin(context.Background(), NativeLogin{
		FNID: "home-nas", Username: "admin", Password: "password",
		DeviceID: "web-device", DeviceName: "FnCPN Test", TwofaCode: "012345", TrustDevice: true,
	})
	if err != nil || session.Token != "web-token" || session.DeviceID != "web-device" {
		t.Fatalf("Web session = %+v, error = %v", session, err)
	}
}

func TestManagerNativeAuthorizationPersistsSessionAndRecoversBeforeConnect(t *testing.T) {
	secrets := newMemorySecretStore()
	store := NewConfigStore(filepath.Join(t.TempDir(), "config.json"), secrets)
	secret := base64.StdEncoding.EncodeToString([]byte("manager-native-secret"))
	authenticator := &fakeNativeAuthenticator{
		login: NativeSession{
			Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
			DeviceID: "stable-device", Token: "short-one", LongToken: "long-one",
			Secret: secret, UpdatedAt: time.Now().UTC(),
		},
		recovered: NativeSession{
			Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
			DeviceID: "stable-device", Token: "short-two", LongToken: "long-one",
			Secret: secret, UpdatedAt: time.Now().UTC(),
		},
	}
	configuration := managerClientConfiguration()
	remote := &fakeRemoteService{
		bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
		configuration: configuration,
		registration: model.DeviceRegistration{
			Device: model.Device{
				ID: "device-1", PublicKey: managerKey(3),
				OverlayAddress: configuration.ClientAddress, Enabled: true,
			},
			Configuration: configuration,
		},
		// First configuration request is rejected as invalid token so that the
		// deferred on-demand session recovery is exercised during Connect.
		failConfigOnce: true,
	}
	var remoteCookieHeaders []string
	manager, err := NewManager(ManagerOptions{
		Store: store,
		Discoverer: fakeDiscoverer{result: Discovery{
			FN: []string{"home-nas.fnos.net:443"},
		}},
		Remote: func(_ string, cookies []Cookie, _ func([]Cookie) error) (RemoteService, error) {
			origin, _ := url.Parse("https://home-nas.fnos.net/app/fncpn")
			remoteCookieHeaders = append(remoteCookieHeaders, cookieHeaderForURL(cookies, origin))
			return remote, nil
		},
		Privileged:    &fakePrivilegedNetwork{},
		Bridge:        &fakeBridge{endpoint: "127.0.0.1:51821"},
		Probe:         fakeLocalProbe{},
		Authenticator: authenticator,
		DeviceName:    "MacBook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.AuthorizeNative(context.Background(), NativeCredentials{
		FNID: "home-nas", Username: "admin", Password: "password-canary",
	}); err != nil {
		t.Fatal(err)
	}
	if authenticator.last.Password != "password-canary" {
		t.Fatal("native password was not passed to the login call")
	}
	for _, value := range secrets.values {
		if strings.Contains(string(value), "password-canary") {
			t.Fatal("native password was persisted")
		}
	}
	diagnostics := manager.Diagnose(context.Background())
	if diagnostics.Username != "admin" || diagnostics.FNID != "home-nas" {
		t.Fatalf("native identity missing from diagnostics: %+v", diagnostics)
	}
	session, found, err := store.LoadNativeSession("home-nas")
	if err != nil || !found {
		t.Fatalf("load native session: found=%v error=%v", found, err)
	}
	session.UpdatedAt = time.Now().Add(-time.Hour)
	if err := store.SaveNativeSession(session); err != nil {
		t.Fatal(err)
	}
	if err := manager.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if authenticator.recoverCalls.Load() != 1 {
		t.Fatal("expired native session was not recovered before reconnect")
	}
	if len(remoteCookieHeaders) < 3 ||
		!strings.Contains(remoteCookieHeaders[len(remoteCookieHeaders)-1], "fnos-token=short-two") {
		t.Fatalf("recovered request reused stale cookies: %v", remoteCookieHeaders)
	}
	cookies, err := store.LoadCookies("home-nas")
	if err != nil {
		t.Fatal(err)
	}
	origin, _ := url.Parse("https://home-nas.fnos.net/app/fncpn")
	if header := cookieHeaderForURL(cookies, origin); !strings.Contains(header, "fnos-token=short-two") {
		t.Fatalf("recovered gateway token was not persisted: %q", header)
	}
}

func TestManagerKeepsNativeAndAdminWebSessionsSeparate(t *testing.T) {
	secrets := newMemorySecretStore()
	store := NewConfigStore(filepath.Join(t.TempDir(), "config.json"), secrets)
	if err := store.SaveCookies("home-nas", []Cookie{{
		Name: "unrelated", Value: "private-cookie", Domain: "home-nas.fnos.net", Path: "/", Secure: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAccessCodeCookie("home-nas", Cookie{
		Name: accessCodeCookieName, Value: "access-session", Domain: "home-nas.fnos.net",
		Path: "/", Secure: true, HostOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	nativeSecret := base64.StdEncoding.EncodeToString([]byte("native-secret"))
	nativeAuth := &fakeNativeAuthenticator{
		login: NativeSession{
			Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
			DeviceID: "native-device", Token: "cli-token", LongToken: "cli-long",
			Secret: nativeSecret, UpdatedAt: time.Now().UTC(),
		},
	}
	webAuth := &fakeAdminWebAuthenticator{
		login: AdminWebSession{
			Version: adminWebSessionVersion, FNID: "home-nas", Username: "admin",
			Token:     "web-token",
			UpdatedAt: time.Now().UTC(),
		},
	}
	configuration := managerClientConfiguration()
	remote := &fakeRemoteService{
		bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
		configuration: configuration,
		registration: model.DeviceRegistration{
			Device: model.Device{
				ID: "device-1", PublicKey: managerKey(3),
				OverlayAddress: configuration.ClientAddress, Enabled: true,
			},
			Configuration: configuration,
		},
	}
	var remoteCookies [][]Cookie
	manager, err := NewManager(ManagerOptions{
		Store: store,
		Discoverer: fakeDiscoverer{result: Discovery{
			FN: []string{"home-nas.fnos.net:443"},
		}},
		Remote: func(_ string, cookies []Cookie, _ func([]Cookie) error) (RemoteService, error) {
			remoteCookies = append(remoteCookies, append([]Cookie(nil), cookies...))
			return remote, nil
		},
		Privileged:       &fakePrivilegedNetwork{},
		Bridge:           &fakeBridge{endpoint: "127.0.0.1:51821"},
		Probe:            fakeLocalProbe{},
		Authenticator:    nativeAuth,
		WebAuthenticator: webAuth,

		AdminWebProbe: func(_ context.Context, fnID string, cookies []Cookie) error {
			origin, _ := url.Parse("https://" + fnID + ".fnos.net/app/fncpn/api/v1/admin/snapshot")
			header := cookieHeaderForURL(cookies, origin)
			if !strings.Contains(header, "fnos-token=web-token") ||
				!strings.Contains(header, "os-access-code=access-session") ||
				strings.Contains(header, "cli-token") || strings.Contains(header, "unrelated") {
				t.Fatalf("management probe did not use Web token and gateway access session: %q", header)
			}
			return nil
		},
		DeviceName: "MacBook",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.AuthorizeNative(context.Background(), NativeCredentials{
		FNID: "home-nas", Username: "admin", Password: "password-canary",
		TwofaCode: "123456", TrustDevice: true,
	}); err != nil {
		t.Fatal(err)
	}
	if nativeAuth.last.TwofaCode != "123456" || !nativeAuth.last.TrustDevice {
		t.Fatalf("two-factor credentials were not forwarded: %+v", nativeAuth.last)
	}
	if webAuth.last.TwofaCode != "123456" || !webAuth.last.TrustDevice {
		t.Fatal("management Web login did not receive the supplied two-factor credentials")
	}
	nativeSession, found, err := store.LoadNativeSession("home-nas")
	if err != nil || !found {
		t.Fatalf("load native session: found=%v error=%v", found, err)
	}
	if nativeSession.Token != "cli-token" || nativeSession.LongToken != "cli-long" ||
		nativeSession.Secret != nativeSecret || nativeSession.DeviceID != "native-device" {
		t.Fatalf("native session was changed by Web login: %+v", nativeSession)
	}
	adminSession, found, err := store.LoadAdminWebSession("home-nas")
	if err != nil || !found {
		t.Fatalf("load admin Web session: found=%v error=%v", found, err)
	}
	if adminSession.Token != "web-token" {
		t.Fatalf("admin Web session was not kept separate: %+v", adminSession)
	}
	if webAuth.last.DeviceID == nativeSession.DeviceID {
		t.Fatalf("login device IDs are not isolated: native=%q web=%q",
			nativeSession.DeviceID, webAuth.last.DeviceID)
	}
	origin, _ := url.Parse("https://home-nas.fnos.net/app/fncpn")
	for _, cookies := range remoteCookies {
		header := cookieHeaderForURL(cookies, origin)
		if !strings.Contains(header, "fnos-token=cli-token") ||
			strings.Contains(header, "web-token") {
			t.Fatalf("tunnel remote received non-CLI credentials: %q", header)
		}
	}

	proxyURL, err := manager.AdminProxyURL(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	parsedProxyURL, err := url.Parse(proxyURL)
	if err != nil || parsedProxyURL.Path != "/app/fncpn" ||
		parsedProxyURL.Query().Get("fncpn_proxy") == "" {
		t.Fatalf("admin proxy URL = %q", proxyURL)
	}
	proxyBaseURL := parsedProxyURL.Scheme + "://" + parsedProxyURL.Host
	defer manager.Close(context.Background())
	if nativeAuth.recoverCalls.Load() != 0 {
		t.Fatal("opening admin proxy recovered the CLI session")
	}
	nativeSession, _, _ = store.LoadNativeSession("home-nas")
	if nativeSession.Token != "cli-token" {
		t.Fatalf("admin proxy changed CLI token to %q", nativeSession.Token)
	}
	cookies, err := store.LoadCookies("home-nas")
	if err != nil {
		t.Fatal(err)
	}
	if header := cookieHeaderForURL(cookies, origin); !strings.Contains(header, "fnos-token=cli-token") {
		t.Fatalf("admin proxy changed CLI gateway cookies: %q", header)
	}
	manager.mu.RLock()
	proxy := manager.adminProxy
	manager.mu.RUnlock()
	request := httptest.NewRequest(http.MethodGet, proxyBaseURL+"/app/fncpn", nil)
	request.Header.Set("Cookie", "fnos-token=browser-token; os-access-code=browser-code")
	proxy.director(request)
	if header := request.Header.Get("Cookie"); !strings.Contains(header, "fnos-token=web-token") ||
		!strings.Contains(header, "os-access-code=access-session") ||
		strings.Contains(header, "cli-token") || strings.Contains(header, "browser-") || strings.Contains(header, "unrelated") {
		t.Fatalf("admin proxy did not use isolated Web token: %q", header)
	}

	if err := store.SaveAccessCodeCookie("home-nas", Cookie{
		Name: accessCodeCookieName, Value: "refreshed-access-session", Domain: "home-nas.fnos.net",
		Path: "/", Secure: true, HostOnly: true,
	}); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, proxyBaseURL+"/app/fncpn/api/v1/admin/snapshot", nil)
	proxy.director(request)
	if header := request.Header.Get("Cookie"); !strings.Contains(header, "os-access-code=refreshed-access-session") {
		t.Fatalf("proxy reused the stale access-code session: %q", header)
	}
	manager.adminWebProbe = func(context.Context, string, []Cookie) error { return accessCodeRequiredError() }
	if _, err := manager.AdminProxyURL(context.Background()); !RequiresAdditionalCredential(err) {
		t.Fatalf("expired access-code session did not request another credential: %v", err)
	}
	if _, found, err := store.LoadAdminWebSession("home-nas"); err != nil || !found {
		t.Fatalf("gateway challenge cleared independent Web token: found=%v err=%v", found, err)
	}
	statusBeforeProbeFailure := manager.Status()
	manager.adminWebProbe = func(context.Context, string, []Cookie) error {
		return model.WithOperation(model.NewError(
			model.ErrorUnavailable, "management probe unavailable", true,
		), "admin_proxy.probe")
	}
	if _, err := manager.AdminProxyURL(context.Background()); err == nil ||
		model.AsError(err).Code != model.ErrorUnavailable {
		t.Fatalf("unavailable admin probe error = %v", err)
	}
	if _, found, err := store.LoadAdminWebSession("home-nas"); err != nil || !found {
		t.Fatalf("network failure cleared admin session: found=%v err=%v", found, err)
	}
	manager.adminWebProbe = func(context.Context, string, []Cookie) error {
		return model.WithOperation(model.NewError(
			model.ErrorAuthRequired, "management session expired", false,
		), "admin_proxy.probe")
	}
	if _, err := manager.AdminProxyURL(context.Background()); err == nil ||
		model.AsError(err).Code != model.ErrorAuthRequired {
		t.Fatalf("expired admin session error = %v", err)
	}
	if session, found, err := store.LoadNativeSession("home-nas"); err != nil || !found ||
		session.Token != "cli-token" {
		t.Fatalf("admin expiry changed native session: found=%v session=%+v err=%v",
			found, session, err)
	}
	if _, found, err := store.LoadAdminWebSession("home-nas"); err != nil || found {
		t.Fatalf("expired admin session was retained: found=%v err=%v", found, err)
	}
	if statusAfter := manager.Status(); statusAfter.State != statusBeforeProbeFailure.State ||
		statusAfter.LastError != statusBeforeProbeFailure.LastError {
		t.Fatalf("admin expiry changed client status: before=%+v after=%+v",
			statusBeforeProbeFailure, statusAfter)
	}
}

func TestManagerWebLoginFailureDoesNotChangeNativeAuthorization(t *testing.T) {
	secrets := newMemorySecretStore()
	store := NewConfigStore(filepath.Join(t.TempDir(), "config.json"), secrets)
	secret := base64.StdEncoding.EncodeToString([]byte("native-secret"))
	nativeAuth := &fakeNativeAuthenticator{login: NativeSession{
		Version: nativeSessionVersion, FNID: "home-nas", Username: "admin",
		DeviceID: "native-device", Token: "cli-token", LongToken: "cli-long",
		Secret: secret, UpdatedAt: time.Now().UTC(),
	}}
	webAuth := &fakeAdminWebAuthenticator{loginErr: errors.New("web login unavailable")}
	configuration := managerClientConfiguration()
	manager, err := NewManager(ManagerOptions{
		Store: store,
		Discoverer: fakeDiscoverer{result: Discovery{
			FN: []string{"home-nas.fnos.net:443"},
		}},
		Remote: func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
			return &fakeRemoteService{
				bootstrap:     Bootstrap{ServerVersion: version.Current, Administrator: true},
				configuration: configuration,
				registration: model.DeviceRegistration{
					Device: model.Device{
						ID: "device-1", PublicKey: managerKey(3),
						OverlayAddress: configuration.ClientAddress, Enabled: true,
					},
					Configuration: configuration,
				},
			}, nil
		},
		Privileged:       &fakePrivilegedNetwork{},
		Bridge:           &fakeBridge{endpoint: "127.0.0.1:51821"},
		Probe:            fakeLocalProbe{},
		Authenticator:    nativeAuth,
		WebAuthenticator: webAuth,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.AuthorizeNative(context.Background(), NativeCredentials{
		FNID: "home-nas", Username: "admin", Password: "password-canary",
	}); err != nil {
		t.Fatalf("Web login failure broke CLI authorization: %v", err)
	}
	if _, found, err := store.LoadAdminWebSession("home-nas"); err != nil || found {
		t.Fatalf("failed Web login persisted an admin session: found=%v err=%v", found, err)
	}
	cookies, err := store.LoadCookies("home-nas")
	if err != nil {
		t.Fatal(err)
	}
	origin, _ := url.Parse("https://home-nas.fnos.net/app/fncpn")
	if header := cookieHeaderForURL(cookies, origin); !strings.Contains(header, "fnos-token=cli-token") {
		t.Fatalf("CLI gateway token was not retained: %q", header)
	}
}

type fakeNativeAuthenticator struct {
	login        NativeSession
	recovered    NativeSession
	last         NativeLogin
	recoverCalls atomic.Int32
}

func (f *fakeNativeAuthenticator) Login(
	_ context.Context,
	request NativeLogin,
) (NativeSession, error) {
	f.last = request
	return f.login, nil
}

func (f *fakeNativeAuthenticator) Recover(
	context.Context,
	NativeSession,
	string,
) (NativeSession, error) {
	f.recoverCalls.Add(1)
	return f.recovered, nil
}

type fakeAdminWebAuthenticator struct {
	login    AdminWebSession
	loginErr error
	last     NativeLogin
}

func (f *fakeAdminWebAuthenticator) WebLogin(
	_ context.Context,
	request NativeLogin,
) (AdminWebSession, error) {
	f.last = request
	session := f.login
	session.DeviceID = request.DeviceID
	return session, f.loginErr
}

func nativeTestRequest(
	t *testing.T,
	ctx context.Context,
	connection *websocket.Conn,
	secret string,
) map[string]any {
	t.Helper()
	messageType, payload, err := connection.Read(ctx)
	if err != nil || messageType != websocket.MessageText {
		t.Fatalf("read native request: type=%v error=%v", messageType, err)
	}
	if secret != "" {
		if len(payload) < 44 {
			t.Fatal("signed native request is too short")
		}
		signature, body := payload[:44], payload[44:]
		key, _ := base64.StdEncoding.DecodeString(secret)
		expected := hmac.New(sha256.New, key)
		_, _ = expected.Write(body)
		if !hmac.Equal(signature, []byte(base64.StdEncoding.EncodeToString(expected.Sum(nil)))) {
			t.Fatal("native request signature mismatch")
		}
		payload = body
	}
	var request map[string]any
	if err := json.Unmarshal(payload, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

func nativeTestResponse(
	t *testing.T,
	ctx context.Context,
	connection *websocket.Conn,
	request map[string]any,
	response map[string]any,
) {
	t.Helper()
	response["reqid"] = request["reqid"]
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	writeContext, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := connection.Write(writeContext, websocket.MessageText, data); err != nil {
		t.Fatal(err)
	}
}

func TestLogTwofaChallengeRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	ctx := logging.WithLogger(context.Background(), logger)
	logTwofaChallenge(ctx, map[string]any{
		"result":            "fail",
		"isTwofaEnforced":   true,
		"isBindTwofaSecret": false,
		"isTrustedDevice":   false,
		"accessToken":       "super-secret-challenge-token",
		"secureEmail":       "owner@example.com",
	}, true, false, "CLI")

	out := buf.String()
	for _, want := range []string{
		`"msg":"fnOS two-factor challenge received"`,
		`"device_type":"CLI"`,
		`"is_twofa_enforced_raw":"bool:true"`,
		`"is_bind_twofa_secret_raw":"bool:false"`,
		`"has_access_token":true`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %s in log output: %s", want, out)
		}
	}
	for _, secret := range []string{"super-secret-challenge-token", "owner@example.com"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked into log output: %s", secret, out)
		}
	}
}

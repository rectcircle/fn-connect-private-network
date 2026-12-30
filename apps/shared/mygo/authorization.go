package main

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// authorizationFlow tracks a single pending native authorization request so
// additional factors (access code / 2FA OTP) reuse the same requestId instead
// of starting a new login session. Mirrors apps/shared/fyne/authorization.go.
type authorizationFlow struct {
	mu          sync.Mutex
	id          string
	fnID        string
	credentials client.NativeAuthorization
}

func (f *authorizationFlow) submit(ctx context.Context, backend daemonClient, input client.NativeAuthorization) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	fnID, err := client.NormalizeFNID(input.FNID)
	if err != nil {
		return err
	}
	if f.id != "" && f.fnID != fnID {
		if err := backend.Call(ctx, client.MethodAuthorizationCancel, client.AuthorizationCancelRequest{RequestID: f.id}, nil); err != nil {
			return err
		}
		f.id = ""
		f.fnID = ""
		f.credentials = client.NativeAuthorization{}
	}
	if f.id == "" {
		var pending client.AuthorizationResult
		if err := backend.Call(ctx, client.MethodAuthorizationBegin, client.AuthorizationRequest{FNID: fnID}, &pending); err != nil {
			return err
		}
		if pending.RequestID == "" {
			return model.NewError(model.ErrorProtocol, "authorization request ID is empty", false)
		}
		f.id = pending.RequestID
		f.fnID = fnID
	}

	input.RequestID = f.id
	input.FNID = fnID
	input.Username = strings.TrimSpace(input.Username)
	input.TwofaCode = strings.TrimSpace(input.TwofaCode)
	if input.Username == "" {
		input.Username = f.credentials.Username
	}
	if input.Password == "" {
		input.Password = f.credentials.Password
	}
	if input.AccessCode == "" {
		input.AccessCode = f.credentials.AccessCode
	}

	err = backend.Call(ctx, client.MethodAuthorizeNative, input, nil)
	if client.RequiresAdditionalCredential(err) {
		input.TwofaCode = ""
		f.credentials = input
		return err
	}
	f.id = ""
	f.fnID = ""
	f.credentials = client.NativeAuthorization{}
	return err
}

func (f *authorizationFlow) cancel(ctx context.Context, backend daemonClient) error {
	f.mu.Lock()
	id := f.id
	f.id = ""
	f.fnID = ""
	f.credentials = client.NativeAuthorization{}
	f.mu.Unlock()

	if id == "" || backend == nil {
		return nil
	}
	return backend.Call(ctx, client.MethodAuthorizationCancel, client.AuthorizationCancelRequest{RequestID: id}, nil)
}

func (f *authorizationFlow) hasPending() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.id != ""
}

func detectAccessCode(ctx context.Context, backend daemonClient, rawFNID string) (bool, error) {
	fnID, err := client.NormalizeFNID(rawFNID)
	if err != nil {
		return false, err
	}
	var status client.AccessCodeStatus
	if err := backend.Call(ctx, client.MethodDetectAccessCode, client.AccessCodeRequest{FNID: fnID}, &status); err != nil {
		return false, err
	}
	return status.Required, nil
}

// fnOSWebLoginURL builds the fnOS web login URL for guiding users to bind 2FA
// when TWO_FACTOR_SETUP_REQUIRED is returned. It prefers the normalized FN
// Connect ID (https://<fnid>.fnos.net/login), falling back to diagnostics.FNID
// and finally diagnostics.NASAddress (http://<ip>:5666/login).
func fnOSWebLoginURL(rawFNID string, diag model.ClientDiagnostics) string {
	if normalized, err := client.NormalizeFNID(rawFNID); err == nil {
		return "https://" + normalized + ".fnos.net/login"
	}
	if normalized, err := client.NormalizeFNID(diag.FNID); err == nil {
		return "https://" + normalized + ".fnos.net/login"
	}
	ip := strings.TrimSpace(diag.NASAddress)
	if ip != "" {
		if strings.Contains(ip, ":") {
			return "http://[" + ip + "]:5666/login"
		}
		return "http://" + ip + ":5666/login"
	}
	return ""
}

// classifyAuthFactor mirrors apps/macos/FnCPNApp.swift loginFailureMessage and
// showLoginChallenge, mapping daemon RemoteCode and ErrorCode to localized UI
// hints and challenge-step transitions.
func classifyAuthFactor(err error, tr func(string) string) (message string, needAccessCode bool, needTwofa bool) {
	if err == nil {
		return "", false, false
	}
	failure := model.AsError(err)
	if failure == nil {
		return err.Error(), false, false
	}
	switch failure.RemoteCode {
	case "ACCESS_CODE_REQUIRED":
		return tr("该 NAS 开启了访问码，请输入访问码"), true, false
	case "ACCESS_CODE_INVALID":
		return tr("访问码不正确，请重试"), true, false
	case "ACCESS_CODE_RATE_LIMITED":
		return tr("访问码尝试次数过多，请稍后重试"), true, false
	case "TWO_FACTOR_REQUIRED":
		return tr("该账号需要两步验证，请输入 OTP"), false, true
	case "TWO_FACTOR_CODE_INVALID":
		return tr("OTP 不正确，请重试"), false, true
	case "TWO_FACTOR_SETUP_REQUIRED":
		// Account has not bound 2FA on fnOS web yet; stay on credentials step
		// rather than entering the OTP input screen (matches FnCPNApp.swift).
		return tr("该账号要求两步验证，请先在 fnOS 网页端完成绑定"), false, false
	}
	if failure.Operation == "native_session.connect" && (failure.Code == model.ErrorUnavailable || failure.Code == model.ErrorTimeout) {
		return tr("服务不可用。请检查网络连接、NAS 上的 FN Connect 是否已启用，以及 FN Connect ID 是否正确。"), false, false
	}
	switch failure.Code {
	case model.ErrorAuthRequired:
		if strings.Contains(failure.Operation, "native_session.authenticate") {
			return tr("用户名或密码无效，请重试"), false, false
		}
		return tr("登录已失效，请重新输入密码"), false, false
	case model.ErrorPermissionDenied:
		return tr("该账号权限不足，无法完成授权"), false, false
	case model.ErrorUnavailable, model.ErrorTimeout:
		return tr("暂时无法连接 fnOS，请检查网络后重试"), false, false
	}
	return describeError(err, tr), false, false
}

func isIPCConnectionClosed(err error, failure *model.Error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	if failure == nil {
		return false
	}
	if failure.Code != model.ErrorProtocol || failure.Message != "daemon returned an invalid response" {
		return false
	}
	detail := strings.ToLower(strings.TrimSpace(failure.Detail))
	return detail == "eof" ||
		detail == "unexpected eof" ||
		strings.Contains(detail, "connection reset") ||
		strings.Contains(detail, "broken pipe") ||
		strings.Contains(detail, "closed network connection")
}

func describeError(err error, tr func(string) string) string {
	if err == nil {
		return ""
	}
	if tr == nil {
		tr = func(s string) string { return s }
	}
	failure := model.AsError(err)
	if failure == nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
			return tr("客户端服务不可用")
		}
		return err.Error()
	}
	if failure.Code == model.ErrorUnavailable && (strings.HasPrefix(failure.Operation, "ipc.") || failure.Message == "daemon is unavailable") {
		return tr("客户端服务不可用")
	}
	if isIPCConnectionClosed(err, failure) {
		return tr("客户端服务不可用")
	}
	switch failure.RemoteCode {
	case "ACCESS_CODE_REQUIRED":
		return tr("该 NAS 开启了访问码，请输入访问码")
	case "ACCESS_CODE_INVALID":
		return tr("访问码不正确，请重试")
	case "ACCESS_CODE_RATE_LIMITED":
		return tr("访问码尝试次数过多，请稍后重试")
	case "TWO_FACTOR_REQUIRED":
		return tr("该账号需要两步验证，请输入 OTP")
	case "TWO_FACTOR_CODE_INVALID":
		return tr("OTP 不正确，请重试")
	case "TWO_FACTOR_SETUP_REQUIRED":
		return tr("该账号要求两步验证，请先在 fnOS 网页端完成绑定")
	}
	if failure.Operation == "native_session.connect" && (failure.Code == model.ErrorUnavailable || failure.Code == model.ErrorTimeout) {
		return tr("服务不可用。请检查网络连接、NAS 上的 FN Connect 是否已启用，以及 FN Connect ID 是否正确。")
	}
	switch failure.Code {
	case model.ErrorAuthRequired:
		if strings.Contains(failure.Operation, "native_session.authenticate") {
			return tr("用户名或密码无效，请重试")
		}
		if strings.TrimSpace(failure.Message) == "请先登录 NAS" {
			return tr("请先登录 NAS")
		}
		return tr("登录已失效，请重新登录。")
	case model.ErrorDeviceRevoked:
		return tr("设备授权已撤销，请重新登录。")
	case model.ErrorServerUnavailable:
		return tr("未找到 FnCPN 服务，请在 fnOS 安装或启动 FnCPN 后重新连接。")
	case model.ErrorPermissionDenied:
		return tr("权限不足，无法完成操作。")
	case model.ErrorVersionIncompatible:
		return versionUpgradeHint(failure, tr)
	case model.ErrorFailedPrecondition:
		if strings.EqualFold(strings.TrimSpace(failure.Message), "DNS lease is no longer active") {
			return tr("DNS 降级")
		}
	}
	if failure.Detail != "" && failure.Message != "" {
		if strings.EqualFold(strings.TrimSpace(failure.Detail), strings.TrimSpace(failure.Message)) {
			return failure.Message
		}
		return failure.Message + " (" + failure.Detail + ")"
	}
	if failure.Message != "" {
		return failure.Message
	}
	return string(failure.Code)
}

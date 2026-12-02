package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"log/slog"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

const (
	MethodLinkSettings        = "link-settings"
	MethodSetLinkSettings     = "set-link-settings"
	MethodStatus              = "status"
	MethodWatchStatus         = "watch-client-status"
	MethodConnect             = "connect"
	MethodDisconnect          = "disconnect"
	MethodRetry               = "retry"
	MethodRecheckNetwork      = "recheck-network"
	MethodContinueRemote      = "continue-remote"
	MethodAuthorize           = "authorize-complete"
	MethodAuthorizeNative     = "authorize-native"
	MethodAuthorizationBegin  = "authorization-begin"
	MethodAuthorizationStatus = "authorization-status"
	MethodAuthorizationWait   = "authorization-wait"
	MethodAuthorizationCancel = "authorization-cancel"
	MethodLogout              = "logout"
	MethodForget              = "forget"
	MethodShutdown            = "shutdown-client-daemon"
	MethodDiagnose            = "diagnose"
	MethodAdminProxy          = "admin-proxy"
	MethodDetectAccessCode    = "detect-access-code"
	defaultAuthorizationTTL   = 5 * time.Minute
)

type Runtime interface {
	Status() model.ClientStatus
	Diagnose(context.Context) model.ClientDiagnostics
	AdminProxyURL(context.Context) (string, error)
	Authorize(context.Context, string, []Cookie) error
	AuthorizeNative(context.Context, NativeCredentials) error
	Connect(context.Context) error
	Disconnect(context.Context) error
	Retry(context.Context) error
	Logout(context.Context) error
	Forget(context.Context) error
}

type Authorization struct {
	RequestID string   `json:"requestId"`
	FNID      string   `json:"fnId"`
	Cookies   []Cookie `json:"cookies"`
}

type NativeAuthorization struct {
	RequestID   string `json:"requestId"`
	FNID        string `json:"fnId"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	AccessCode  string `json:"accessCode,omitempty"`
	TwofaCode   string `json:"twofaCode,omitempty"`
	TrustDevice bool   `json:"trustDevice,omitempty"`
}

// AccessCodeRequest asks whether the gateway blocks unauthenticated requests
// behind an access code, so the UI can show the field before the user signs in.
type AccessCodeRequest struct {
	FNID string `json:"fnId"`
}

type AccessCodeStatus struct {
	Required bool `json:"required"`
}

type AuthorizationRequest struct {
	RequestID string `json:"requestId,omitempty"`
	FNID      string `json:"fnId,omitempty"`
}

type AuthorizationCancelRequest struct {
	RequestID string       `json:"requestId"`
	Failure   *model.Error `json:"failure,omitempty"`
}

type AuthorizationResult struct {
	RequestID string       `json:"requestId"`
	State     string       `json:"state"`
	Error     *model.Error `json:"error,omitempty"`
}

type StatusWatchRequest struct {
	After uint64 `json:"after"`
}

type StatusWatchResult struct {
	Changed    bool               `json:"changed"`
	Generation uint64             `json:"generation"`
	Status     model.ClientStatus `json:"status"`
}

type pendingAuthorization struct {
	fnID      string
	state     string
	err       *model.Error
	createdAt time.Time
	started   bool
	cancel    context.CancelFunc
	timer     *time.Timer
	changed   chan struct{}
}

// Implemented by Manager and platform runtimes that embed it.
type entryPresentationRuntime interface {
	entryEnvelope(context.Context, CloudflareEntryStatus) EntrySnapshot
	cloudflareEntryStatus(context.Context, bool) (CloudflareEntryStatus, error)
}

type Service struct {
	Logger           *slog.Logger
	mu               sync.RWMutex
	runtime          Runtime
	pending          map[string]pendingAuthorization
	authorizationTTL time.Duration
	shutdown         func()
}

func NewWithRuntime(runtime Runtime) *Service {
	return &Service{
		runtime:          runtime,
		pending:          make(map[string]pendingAuthorization),
		authorizationTTL: defaultAuthorizationTTL,
	}
}

func (s *Service) SetShutdownHandler(shutdown func()) {
	s.mu.Lock()
	s.shutdown = shutdown
	s.mu.Unlock()
}

func (s *Service) Handle(
	ctx context.Context,
	request ipc.Request,
) ipc.Response {
	if peer, ok := ipc.PeerIdentityFromContext(ctx); ok && peer.SID == "S-1-5-18" && request.Method != MethodShutdown {
		return ipc.Failure(request.ID, model.NewError(
			model.ErrorPermissionDenied,
			"LocalSystem may only stop the client daemon",
			false,
		))
	}
	var err error
	switch request.Method {
	case "measurement-preview":
		input, err := ipc.DecodeParams[MeasurementPreviewRequest](request)
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		runtime, ok := s.runtime.(interface {
			MeasurementPreview(context.Context, MeasurementPreviewRequest) (MeasurementPreview, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "测速预览不可用", false))
		}
		result, err := runtime.MeasurementPreview(ctx, input)
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		return ipc.Success(request.ID, result)
	case "cloudflare-address":
		input, e := ipc.DecodeParams[cf.AddressDraft](request)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		return ipc.Success(request.ID, cf.EditAddress(input))
	case "prepare-cloudflare-entry":
		input, e := ipc.DecodeParams[EntryEditRequest](request)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		runtime, ok := s.runtime.(interface {
			PrepareCloudflareEntry(context.Context, EntryEditRequest) (EntryEditPreview, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "入口编辑不可用", false))
		}
		result, e := runtime.PrepareCloudflareEntry(ctx, input)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		return ipc.Success(request.ID, result)
	case "cloudflare-entry-report":
		runtime, ok := s.runtime.(interface {
			CloudflareEntryReport(context.Context) (CloudflareEntryStatus, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "入口结果不可用", false))
		}
		result, e := runtime.CloudflareEntryReport(ctx)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		if presenter, ok := s.runtime.(entryPresentationRuntime); ok {
			return ipc.Success(request.ID, presenter.entryEnvelope(ctx, result))
		}
		return ipc.Success(request.ID, result)
	case "prepare-entry-application":
		input, e := ipc.DecodeParams[EntryApplicationSelection](request)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		runtime, ok := s.runtime.(interface {
			PrepareEntryApplication(context.Context, EntryApplicationSelection) (EntryApplicationPreview, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "入口编辑不可用", false))
		}
		result, e := runtime.PrepareEntryApplication(ctx, input)
		if e != nil {
			return ipc.Failure(request.ID, e)
		}
		return ipc.Success(request.ID, result)
	case "entry-selection":
		runtime, ok := s.runtime.(interface {
			EntrySelection(context.Context) (EntrySelectionView, error)
			SetEntrySelection(context.Context, string, string) (EntrySelectionView, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "入口选择不可用", false))
		}
		var in struct {
			FNID string `json:"fnId"`
			Mode string `json:"mode"`
		}
		if len(request.Params) > 0 {
			in, err = ipc.DecodeParams[struct {
				FNID string `json:"fnId"`
				Mode string `json:"mode"`
			}](request)
			if err != nil {
				return ipc.Failure(request.ID, err)
			}
		}
		var view EntrySelectionView
		if in.Mode != "" {
			view, err = runtime.SetEntrySelection(ctx, in.FNID, in.Mode)
		} else {
			view, err = runtime.EntrySelection(ctx)
		}
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		return ipc.Success(request.ID, view)
	case "cellular-mode":
		runtime, ok := s.runtime.(interface {
			CellularMode() CellularEntryView
			SetCellularMode(context.Context, string, string) (CellularEntryView, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "蜂窝数据模式不可用", false))
		}
		var in struct {
			FNID string `json:"fnId"`
			Mode string `json:"mode"`
		}
		if len(request.Params) > 0 {
			in, err = ipc.DecodeParams[struct {
				FNID string `json:"fnId"`
				Mode string `json:"mode"`
			}](request)
			if err != nil {
				return ipc.Failure(request.ID, err)
			}
		}
		if in.Mode != "" {
			result, e := runtime.SetCellularMode(ctx, in.FNID, in.Mode)
			if e != nil {
				return ipc.Failure(request.ID, e)
			}
			return ipc.Success(request.ID, result)
		}
		return ipc.Success(request.ID, runtime.CellularMode())
	case "cloudflare-entry", "cloudflare-entry-candidates", "set-cloudflare-entry":
		runtime, ok := s.runtime.(interface {
			CloudflareEntry(context.Context) (CloudflareEntryStatus, error)
			RefreshCloudflareEntry(context.Context, string) (CloudflareEntryStatus, error)
			SetCloudflareEntry(context.Context, CloudflareEntryRequest) (CloudflareEntryStatus, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "Cloudflare entry settings unavailable", false))
		}
		var result CloudflareEntryStatus
		if request.Method == "cloudflare-entry-candidates" {
			var in struct {
				IPVersion string `json:"ipVersion"`
			}
			in, err = ipc.DecodeParams[struct {
				IPVersion string `json:"ipVersion"`
			}](request)
			if err == nil {
				result, err = runtime.RefreshCloudflareEntry(ctx, in.IPVersion)
			}
		} else if request.Method == "cloudflare-entry" {
			var options struct {
				LocalOnly bool `json:"localOnly"`
			}
			if len(request.Params) > 0 {
				options, err = ipc.DecodeParams[struct {
					LocalOnly bool `json:"localOnly"`
				}](request)
			}
			if err == nil {
				if presenter, ok := s.runtime.(entryPresentationRuntime); ok && options.LocalOnly {
					result, err = presenter.cloudflareEntryStatus(ctx, true)
				} else {
					result, err = runtime.CloudflareEntry(ctx)
				}
			}
		} else {
			var input CloudflareEntryRequest
			input, err = ipc.DecodeParams[CloudflareEntryRequest](request)
			if err == nil {
				result, err = runtime.SetCloudflareEntry(ctx, input)
			}
		}
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		if presenter, ok := s.runtime.(entryPresentationRuntime); ok {
			return ipc.Success(request.ID, presenter.entryEnvelope(ctx, result))
		}
		return ipc.Success(request.ID, result)
	case "build-info":
		return ipc.Success(request.ID, map[string]string{"version": version.Current, "commit": version.Revision})
	case MethodLinkSettings, MethodSetLinkSettings:
		runtime, ok := s.runtime.(interface {
			LinkSettings(context.Context) (LinkSettings, error)
			SetLinkSettings(context.Context, LinkSettings) (LinkSettings, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "link settings are unavailable", false))
		}
		if request.Method == MethodLinkSettings {
			result, err := runtime.LinkSettings(ctx)
			if err != nil {
				return ipc.Failure(request.ID, err)
			}
			return ipc.Success(request.ID, result)
		}
		input, err := ipc.DecodeParams[LinkSettings](request)
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		result, err := runtime.SetLinkSettings(ctx, input)
		if err != nil {
			return ipc.Failure(request.ID, err)
		}
		return ipc.Success(request.ID, result)

	case MethodStatus:
		return ipc.Success(request.ID, s.runtime.Status())
	case MethodWatchStatus:
		input, decodeErr := ipc.DecodeParams[StatusWatchRequest](request)
		if decodeErr != nil {
			return ipc.Failure(request.ID, decodeErr)
		}
		watcher, ok := s.runtime.(interface {
			WatchStatus(context.Context, uint64) StatusWatchResult
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(
				model.ErrorFailedPrecondition,
				"client status watch is unavailable",
				false,
			))
		}
		return ipc.Success(
			request.ID,
			watcher.WatchStatus(ctx, input.After),
		)
	case MethodDiagnose:
		return ipc.Success(request.ID, s.runtime.Diagnose(ctx))
	case MethodAdminProxy:
		base, proxyErr := s.runtime.AdminProxyURL(ctx)
		if proxyErr != nil {
			return ipc.Failure(request.ID, model.PublicError(proxyErr))
		}
		return ipc.Success(request.ID, map[string]string{"url": base})
	case MethodDetectAccessCode:
		input, decodeErr := ipc.DecodeParams[AccessCodeRequest](request)
		if decodeErr != nil {
			return ipc.Failure(request.ID, decodeErr)
		}
		detector, ok := s.runtime.(interface {
			DetectAccessCode(context.Context, string) (bool, error)
		})
		if !ok {
			return ipc.Failure(request.ID, model.NewError(
				model.ErrorFailedPrecondition,
				"access code detection is unavailable",
				false,
			))
		}
		required, detectErr := detector.DetectAccessCode(ctx, input.FNID)
		if detectErr != nil {
			return ipc.Failure(request.ID, detectErr)
		}
		return ipc.Success(request.ID, AccessCodeStatus{Required: required})
	case MethodConnect:
		err = s.runtime.Connect(ctx)
	case MethodDisconnect:
		err = s.runtime.Disconnect(ctx)
	case MethodContinueRemote:
		continuer, ok := s.runtime.(interface{ ContinueRemoteConnection() })
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorFailedPrecondition, "local network permission wait is unavailable", false))
		}
		continuer.ContinueRemoteConnection()
	case MethodRecheckNetwork:
		checker, ok := s.runtime.(interface{ RecheckNetwork() })
		if !ok {
			return ipc.Failure(request.ID, model.NewError(model.ErrorFailedPrecondition, "network recheck is unavailable", false))
		}
		checker.RecheckNetwork()
	case MethodRetry:
		err = s.runtime.Retry(ctx)
	case MethodAuthorizationBegin:
		return s.beginAuthorization(request)
	case MethodAuthorizationStatus:
		return s.authorizationStatus(request)
	case MethodAuthorizationWait:
		return s.authorizationWait(ctx, request)
	case MethodAuthorizationCancel:
		return s.cancelAuthorization(request)
	case MethodAuthorize:
		authorization, decodeErr := ipc.DecodeParams[Authorization](request)
		if decodeErr != nil {
			err = decodeErr
		} else {
			authorizationContext, startErr := s.startAuthorization(ctx, authorization.RequestID, authorization.FNID)
			if startErr != nil {
				err = startErr
			} else {
				err = s.runtime.Authorize(
					authorizationContext,
					authorization.FNID,
					authorization.Cookies,
				)
				err = s.finishAuthorization(authorization.RequestID, err)
			}
		}
	case MethodAuthorizeNative:
		authorization, decodeErr := ipc.DecodeParams[NativeAuthorization](request)
		if decodeErr != nil {
			err = decodeErr
		} else {
			authorizationContext, startErr := s.startAuthorization(ctx, authorization.RequestID, authorization.FNID)
			if startErr != nil {
				err = startErr
			} else {
				err = s.runtime.AuthorizeNative(authorizationContext, NativeCredentials{
					FNID:        authorization.FNID,
					Username:    authorization.Username,
					Password:    authorization.Password,
					AccessCode:  authorization.AccessCode,
					TwofaCode:   authorization.TwofaCode,
					TrustDevice: authorization.TrustDevice,
				})
				if RequiresAdditionalCredential(err) {
					// The gateway or account asked for one more factor. Keep the
					// authorization request pending so the UI can retry with the
					// same request ID instead of starting a new sign-in.
					s.pauseAuthorization(authorization.RequestID)
					return ipc.Failure(request.ID, err)
				}
				err = s.finishAuthorization(authorization.RequestID, err)
			}
		}
	case MethodLogout:
		err = s.runtime.Logout(ctx)
	case MethodForget:
		err = s.runtime.Forget(ctx)
	case MethodShutdown:
		shutdown, shutdownErr := s.PrepareMaintenanceShutdown()
		if shutdownErr != nil {
			return ipc.Failure(request.ID, shutdownErr)
		}
		go shutdown()
	default:
		err = model.NewError(
			model.ErrorInvalidArgument,
			"unsupported client method",
			false,
		)
	}
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	return ipc.Success(request.ID, s.runtime.Status())
}

func (s *Service) beginAuthorization(request ipc.Request) ipc.Response {
	input, err := ipc.DecodeParams[AuthorizationRequest](request)
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	fnID, err := normalizeFNID(input.FNID)
	if err != nil {
		return ipc.Failure(request.ID, model.WrapError(
			model.ErrorInvalidArgument,
			"invalid FN ID",
			false,
			err,
		))
	}
	id, err := authorizationID()
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	now := time.Now()
	ttl := s.authorizationLifetime()
	s.mu.Lock()
	for pendingID, pending := range s.pending {
		if now.Sub(pending.createdAt) > ttl {
			pending = s.expireAuthorizationLocked(pendingID, pending, now)
			if pending.started {
				continue
			}
			if pending.timer != nil {
				pending.timer.Stop()
			}
			if pending.cancel != nil {
				pending.cancel()
			}
			delete(s.pending, pendingID)
		}
	}
	pending := pendingAuthorization{
		fnID:      fnID,
		state:     "pending",
		createdAt: now,
		changed:   make(chan struct{}),
	}
	pending.timer = time.AfterFunc(ttl, func() {
		s.expireAuthorization(id)
	})
	s.pending[id] = pending
	s.mu.Unlock()
	s.logger().Info("authorization requested", "authorization_id", id, "fn_id", fnID)
	return ipc.Success(request.ID, AuthorizationResult{
		RequestID: id,
		State:     "pending",
	})
}

func (s *Service) authorizationStatus(request ipc.Request) ipc.Response {
	input, err := ipc.DecodeParams[AuthorizationRequest](request)
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[input.RequestID]
	if !ok {
		return ipc.Failure(request.ID, model.NewError(
			model.ErrorNotFound,
			"authorization request was not found",
			false,
		))
	}
	pending = s.expireAuthorizationLocked(input.RequestID, pending, time.Now())
	result := AuthorizationResult{
		RequestID: input.RequestID,
		State:     pending.state,
		Error:     pending.err,
	}
	if pending.state != "pending" && !pending.started {
		if pending.timer != nil {
			pending.timer.Stop()
		}
		delete(s.pending, input.RequestID)
	}
	return ipc.Success(request.ID, result)
}

func (s *Service) authorizationWait(
	ctx context.Context,
	request ipc.Request,
) ipc.Response {
	input, err := ipc.DecodeParams[AuthorizationRequest](request)
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	s.mu.Lock()
	pending, ok := s.pending[input.RequestID]
	if !ok {
		s.mu.Unlock()
		return ipc.Failure(request.ID, model.NewError(
			model.ErrorNotFound,
			"authorization request was not found",
			false,
		))
	}
	pending = s.expireAuthorizationLocked(input.RequestID, pending, time.Now())
	if pending.state != "pending" {
		result := authorizationResult(input.RequestID, pending)
		if !pending.started {
			delete(s.pending, input.RequestID)
		}
		s.mu.Unlock()
		return ipc.Success(request.ID, result)
	}
	changed := pending.changed
	s.mu.Unlock()

	select {
	case <-ctx.Done():
		return ipc.Failure(request.ID, model.AsError(ctx.Err()))
	case <-changed:
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok = s.pending[input.RequestID]
	if !ok {
		return ipc.Failure(request.ID, model.NewError(
			model.ErrorNotFound,
			"authorization request was not found",
			false,
		))
	}
	pending = s.expireAuthorizationLocked(input.RequestID, pending, time.Now())
	result := authorizationResult(input.RequestID, pending)
	if pending.state != "pending" && !pending.started {
		delete(s.pending, input.RequestID)
	}
	return ipc.Success(request.ID, result)
}

func authorizationResult(
	requestID string,
	pending pendingAuthorization,
) AuthorizationResult {
	return AuthorizationResult{
		RequestID: requestID,
		State:     pending.state,
		Error:     pending.err,
	}
}

func (s *Service) cancelAuthorization(request ipc.Request) ipc.Response {
	input, err := ipc.DecodeParams[AuthorizationCancelRequest](request)
	if err != nil {
		return ipc.Failure(request.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[input.RequestID]
	if !ok {
		return ipc.Failure(request.ID, model.NewError(
			model.ErrorNotFound,
			"authorization request was not found",
			false,
		))
	}
	pending = s.expireAuthorizationLocked(input.RequestID, pending, time.Now())
	if pending.state != "pending" {
		return ipc.Success(request.ID, AuthorizationResult{
			RequestID: input.RequestID,
			State:     pending.state,
			Error:     pending.err,
		})
	}
	if pending.timer != nil {
		pending.timer.Stop()
	}
	if pending.cancel != nil {
		pending.cancel()
		pending.cancel = nil
	}
	pending.state = "canceled"
	pending.err = model.NewError(model.ErrorCanceled, "authorization canceled", false)
	if input.Failure != nil {
		if !model.IsErrorCode(input.Failure.Code) {
			input.Failure.Code = model.ErrorInternal
		}
		pending.state = "failed"
		pending.err = model.PublicError(model.WithOperation(input.Failure, "authorization.ui"))
	}
	closeAuthorizationChange(pending)
	s.pending[input.RequestID] = pending
	if input.Failure != nil {
		return ipc.Failure(request.ID, pending.err)
	}
	s.logger().Info("authorization canceled", "authorization_id", input.RequestID, "fn_id", pending.fnID)
	return ipc.Success(request.ID, AuthorizationResult{
		RequestID: input.RequestID,
		State:     pending.state,
		Error:     pending.err,
	})
}

func (s *Service) startAuthorization(
	ctx context.Context,
	requestID string,
	fnID string,
) (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[requestID]
	if !ok {
		return nil, model.NewError(
			model.ErrorFailedPrecondition,
			"authorization request is not pending",
			false,
		)
	}
	pending = s.expireAuthorizationLocked(
		requestID,
		pending,
		time.Now(),
	)
	if pending.state != "pending" {
		if pending.err != nil {
			return nil, pending.err
		}
		return nil, model.NewError(
			model.ErrorFailedPrecondition,
			"authorization request is not pending",
			false,
		)
	}
	if pending.fnID != fnID {
		return nil, model.NewError(
			model.ErrorInvalidArgument,
			"authorization FN ID does not match its request",
			false,
		)
	}
	if pending.started {
		return nil, model.NewError(
			model.ErrorFailedPrecondition,
			"authorization request is already being processed",
			false,
		)
	}
	authorizationContext, cancel := context.WithDeadline(
		ctx,
		pending.createdAt.Add(s.authorizationLifetime()),
	)
	pending.started = true
	pending.cancel = cancel
	s.pending[requestID] = pending
	logger := logging.FromContext(ctx, s.logger()).With("authorization_id", requestID)
	logger.Info("authorization credentials received", "fn_id", pending.fnID)
	authorizationContext = logging.WithLogger(authorizationContext, logger)
	return authorizationContext, nil
}

func (s *Service) finishAuthorization(requestID string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[requestID]
	if !ok {
		return err
	}
	if pending.cancel != nil {
		pending.cancel()
		pending.cancel = nil
	}
	pending.started = false
	pending = s.expireAuthorizationLocked(requestID, pending, time.Now())
	if pending.state != "pending" {
		s.pending[requestID] = pending
		if pending.err != nil {
			return pending.err
		}
		return model.NewError(
			model.ErrorFailedPrecondition,
			"authorization request is not pending",
			false,
		)
	}
	if pending.timer != nil {
		pending.timer.Stop()
	}
	if err == nil {
		pending.state = "succeeded"
		pending.err = nil
		s.logger().Info("authorization completed",
			"authorization_id", requestID, "fn_id", pending.fnID,
			"elapsed_ms", time.Since(pending.createdAt).Milliseconds())
	} else {
		pending.state = "failed"
		pending.err = model.PublicError(err)
	}
	closeAuthorizationChange(pending)
	s.pending[requestID] = pending
	return err
}

// pauseAuthorization releases the in-flight attempt but keeps the request
// pending, so the UI can submit the access code or two-factor code that the
// gateway or account just asked for under the same request ID.
func (s *Service) pauseAuthorization(requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[requestID]
	if !ok {
		return
	}
	if pending.cancel != nil {
		pending.cancel()
		pending.cancel = nil
	}
	pending.started = false
	s.pending[requestID] = pending
}

// RequiresAdditionalCredential reports a sign-in rejection that only needs one
// more user-supplied factor, rather than a terminal authorization failure. The
// daemon keeps such an authorization request pending so it can be retried.
func RequiresAdditionalCredential(err error) bool {
	failure := model.AsError(err)
	if failure == nil || failure.Code != model.ErrorFailedPrecondition {
		return false
	}
	switch failure.RemoteCode {
	case "ACCESS_CODE_INVALID", "ACCESS_CODE_REQUIRED", "ACCESS_CODE_RATE_LIMITED",
		"TWO_FACTOR_REQUIRED", "TWO_FACTOR_SETUP_REQUIRED", "TWO_FACTOR_CODE_INVALID":
		return true
	default:
		return false
	}
}

func (s *Service) expireAuthorization(requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, ok := s.pending[requestID]
	if !ok {
		return
	}
	s.expireAuthorizationLocked(requestID, pending, time.Now())
}

func (s *Service) expireAuthorizationLocked(
	requestID string,
	pending pendingAuthorization,
	now time.Time,
) pendingAuthorization {
	if pending.state != "pending" ||
		now.Before(pending.createdAt.Add(s.authorizationLifetime())) {
		return pending
	}
	if pending.cancel != nil {
		pending.cancel()
		pending.cancel = nil
	}
	pending.state = "failed"
	pending.err = model.NewError(
		model.ErrorTimeout,
		"authorization request expired",
		true,
	)
	pending.err.Operation = "authorization.wait"
	pending.err.RequestID = model.SafeRequestID(requestID)
	s.logger().Error("authorization expired", logging.ErrorAttrs(pending.err)...)
	closeAuthorizationChange(pending)
	s.pending[requestID] = pending
	return pending
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func closeAuthorizationChange(pending pendingAuthorization) {
	if pending.changed != nil {
		close(pending.changed)
	}
}

func (s *Service) authorizationLifetime() time.Duration {
	if s.authorizationTTL <= 0 {
		return defaultAuthorizationTTL
	}
	return s.authorizationTTL
}

func authorizationID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func cloneStatus(status model.ClientStatus) model.ClientStatus {
	cloned := status
	if status.DNS.LastError != nil {
		copied := *status.DNS.LastError
		cloned.DNS.LastError = &copied
	}
	if status.LastError != nil {
		copied := *status.LastError
		cloned.LastError = &copied
	}
	return cloned
}

// PrepareMaintenanceShutdown shares the normal shutdown lifecycle without reading
// user status or depending on the business IPC request/response schema.
func (s *Service) PrepareMaintenanceShutdown() (func(), error) {
	s.mu.RLock()
	shutdown := s.shutdown
	s.mu.RUnlock()
	if shutdown == nil {
		return nil, model.NewError(model.ErrorFailedPrecondition, "client daemon cannot be stopped", false)
	}
	return shutdown, nil
}

const MethodSpeedTest = "speedtest"

func (s *Service) HandleStream(ctx context.Context, request ipc.Request, emit func(ipc.Response) error) bool {
	if peer, ok := ipc.PeerIdentityFromContext(ctx); ok && peer.SID == "S-1-5-18" && (request.Method == "optimize-cloudflare-entry" || request.Method == "optimize-smart-cloudflare" || request.Method == MethodSpeedTest) {
		_ = emit(ipc.Failure(request.ID, model.NewError(model.ErrorPermissionDenied, "LocalSystem may only stop the daemon", false)))
		return true
	}
	if request.Method == "optimize-smart-cloudflare" {
		runtime, ok := s.runtime.(interface {
			OptimizeSmartCloudflare(context.Context, func(CloudflareEntryStatus) error) error
		})
		if !ok {
			_ = emit(ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "智能入口不可用", false)))
			return true
		}
		if err := runtime.OptimizeSmartCloudflare(ctx, func(status CloudflareEntryStatus) error {
			if presenter, ok := s.runtime.(entryPresentationRuntime); ok {
				return emit(ipc.Success(request.ID, presenter.entryEnvelope(ctx, status)))
			}
			return emit(ipc.Success(request.ID, status))
		}); err != nil {
			_ = emit(ipc.Failure(request.ID, err))
		}
		return true
	}
	if request.Method == "optimize-cloudflare-entry" {
		runtime, ok := s.runtime.(interface {
			OptimizeCloudflareEntry(context.Context, func(CloudflareEntryStatus) error) error
		})
		if !ok {
			_ = emit(ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "Cloudflare entry optimization unavailable", false)))
			return true
		}
		if err := runtime.OptimizeCloudflareEntry(ctx, func(status CloudflareEntryStatus) error {
			if presenter, ok := s.runtime.(entryPresentationRuntime); ok {
				return emit(ipc.Success(request.ID, presenter.entryEnvelope(ctx, status)))
			}
			return emit(ipc.Success(request.ID, status))
		}); err != nil {
			_ = emit(ipc.Failure(request.ID, err))
		}
		return true
	}
	if request.Method != MethodSpeedTest {
		return false
	}
	if peer, ok := ipc.PeerIdentityFromContext(ctx); ok && peer.SID == "S-1-5-18" {
		_ = emit(ipc.Failure(request.ID, model.NewError(model.ErrorPermissionDenied, "LocalSystem may only stop the daemon", false)))
		return true
	}
	runtime, ok := s.runtime.(interface {
		RunSpeedTest(context.Context, SpeedTestRequest, func(SpeedTestStatus) error) error
	})
	if !ok {
		_ = emit(ipc.Failure(request.ID, model.NewError(model.ErrorUnavailable, "speed test unavailable", false)))
		return true
	}
	input, err := ipc.DecodeParams[SpeedTestRequest](request)
	if err == nil {
		err = runtime.RunSpeedTest(ctx, input, func(status SpeedTestStatus) error {
			return emit(ipc.Success(request.ID, struct {
				SpeedTestStatus
				View cf.MeasurementView `json:"view"`
			}{status, speedView(status)}))
		})
	}
	if err != nil {
		_ = emit(ipc.Failure(request.ID, err))
	}
	return true
}

// Leave time for the optimizer to send its terminal result and release resources.
func (s *Service) RequestTimeout(request ipc.Request) time.Duration {
	switch request.Method {
	case "authorize-native", "authorization-wait", "cloudflare-entry-candidates", "connect", "retry", "set-cloudflare-entry", "optimize-cloudflare-entry", "optimize-smart-cloudflare", MethodSpeedTest:
		return LocalOperationTimeout(request.Method)
	default:
		return 0
	}
}

// LocalOperationTimeout keeps socket, embedded and platform message bridges on
// the same operation budget. It is unrelated to remote version admission.
func LocalOperationTimeout(method string) time.Duration {
	if method == MethodSpeedTest {
		return 5 * time.Minute
	}
	if method == "authorize-native" || method == "authorization-wait" {
		return 310 * time.Second
	}
	if method == "cloudflare-entry-candidates" {
		return 90 * time.Second
	}
	if method == "connect" || method == "retry" || method == "set-cloudflare-entry" {
		return 10 * time.Minute
	}
	if method == "optimize-cloudflare-entry" || method == "optimize-smart-cloudflare" {
		return cloudflareEntryMeasurementTimeout + 10*time.Second
	}
	return 30 * time.Second
}

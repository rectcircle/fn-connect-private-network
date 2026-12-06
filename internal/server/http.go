package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/cftcp"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/notify"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

const (
	maxRequestBody = 64 << 10
	watchTimeout   = 25 * time.Second
)

type serverSnapshot struct {
	cloudflare model.CloudflareStatus
	state      model.ServerState
	network    model.ServerNetworkSnapshot
	activity   map[string]deviceActivity
}

type adminSnapshot struct {
	CloudflareTCPBootLoad bool                        `json:"cloudflareTCPBootLoad,omitempty"`
	CloudflareTCPModule   string                      `json:"cloudflareTCPModule,omitempty"`
	CloudflareTest        *CloudflareOptimization     `json:"cloudflareTest,omitempty"`
	Cloudflare            model.CloudflareStatus      `json:"cloudflare"`
	ServerVersion         string                      `json:"serverVersion"`
	Settings              model.ServerSettings        `json:"settings"`
	ServerAddress         string                      `json:"serverAddress"`
	Devices               []adminDevice               `json:"devices"`
	Network               model.ServerNetworkSnapshot `json:"network"`
}

type HTTPServer struct {
	*Service
	privateAPI     *PrivateAPIService
	cfEntryHealth  func(context.Context, string) error
	cfEntryRank    func(context.Context, func(string) error) ([]string, error)
	cfEntryNetwork func() string
	cfEntryMu      sync.Mutex
	cfEntryCache   cfAccessCache
	cfProbe        func(context.Context, string, string) error
	cfStart        func(context.Context, model.CloudflareSettings) (cfTestTunnel, error)
	cfUpload       func(context.Context, *http.Client, string, http.Header, string, func(cf.Sample) error, []byte) cf.Sample
	cfDownload     func(context.Context, *http.Client, string, http.Header, string, func(cf.Sample) error, ...[]byte) cf.Sample
	cfLatency      func(context.Context, *http.Client, string, []byte) (time.Duration, error)
	nasInfo        func(context.Context) fnOSInfo
	handler        http.Handler
}

func NewHTTPHandler(service *Service, privateAPI *PrivateAPIService) *HTTPServer {
	var readFNID func(context.Context) (string, error)
	if network, ok := service.network.(interface {
		FNConnectID(context.Context) (string, error)
	}); ok {
		readFNID = network.FNConnectID
	}
	server := &HTTPServer{
		Service:    service,
		privateAPI: privateAPI,
		nasInfo:    newFNOSInfoReader(readFNID, fnOSGatewaySettings).read,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/cloudflare/candidates", server.authenticated(true, server.cloudflareCandidates))
	mux.HandleFunc("POST /api/v1/admin/cloudflare/test-apply", server.authenticated(true, server.applyCFTest))
	mux.HandleFunc("GET /api/v1/admin/cloudflare/ipv6", server.authenticated(true, server.cloudflareIPv6))
	mux.HandleFunc("POST /api/v1/admin/cloudflare/form-preview", server.authenticated(true, server.cloudflareFormPreview))
	mux.HandleFunc("POST /api/v1/admin/cloudflare/test-preview", server.authenticated(true, server.cloudflareTestPreview))
	mux.HandleFunc("POST /api/v1/admin/cloudflare/optimize", server.authenticated(true, server.optimizeCloudflare))
	mux.HandleFunc("GET /version", server.authenticated(false, func(w http.ResponseWriter, r *http.Request) {
		server.writeJSON(w, http.StatusOK, map[string]string{"serverVersion": version.Current})
	}))
	mux.HandleFunc("GET /", serveIndex)
	mux.HandleFunc("POST /api/v1/admin/dns-test", server.authenticated(true, server.dnsTest))
	mux.HandleFunc(
		"GET /api/v1/bootstrap",
		server.authenticated(false, server.bootstrap),
	)
	mux.HandleFunc(
		"GET /api/v1/admin/devices",
		server.authenticated(true, server.listDevices),
	)
	mux.HandleFunc(
		"DELETE /api/v1/admin/devices/{id}",
		server.authenticated(true, server.deleteDevice),
	)
	mux.HandleFunc(
		"GET /api/v1/admin/snapshot",
		server.authenticated(true, server.adminSnapshot),
	)
	mux.HandleFunc(
		"POST /api/v1/devices",
		server.authenticated(false, server.createDevice),
	)
	mux.HandleFunc(
		"GET /api/v1/devices/{id}/config",
		server.authenticated(false, server.deviceConfiguration),
	)
	mux.HandleFunc("POST /api/v1/devices/{id}/config", server.authenticated(false, server.activateDeviceLink))
	mux.HandleFunc(
		// Historical configuration URL and response shape are retained for v1 clients.
		// It now supplies shared private API endpoints plus the probe-only key.
		"GET /api/v1/devices/{id}/local-probe",
		server.authenticated(false, server.privateAPIConfiguration),
	)
	mux.HandleFunc(
		"PUT /api/v1/admin/networks",
		server.authenticated(true, server.updateNetworks),
	)
	mux.Handle(
		"GET /relay/v1/wireguard",
		server.authenticated(false, newRelayHandler(service, service.logger).ServeHTTP),
	)
	server.handler = stripGatewayPrefix(mux)
	return server
}

func (s *HTTPServer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	requestID, err := newID()
	if err != nil {
		writeHTTPError(s.logger, writer, request, model.WithOperation(err, "http.request_id"))
		return
	}
	writer.Header().Set("X-Request-ID", requestID)
	writer.Header().Set("X-FnCPN-Version", version.Current)
	writer.Header().Set("Cache-Control", "no-store")
	request = request.WithContext(logging.WithLogger(request.Context(),
		s.logger.With("http_request_id", requestID)))
	tracked := &errorResponseWriter{ResponseWriter: writer}
	if clientVersion := request.Header.Get("X-FnCPN-Client-Version"); clientVersion != "" && request.URL.Path != "/version" && request.URL.Path != "/app/fncpn/version" {
		if err := version.Check(clientVersion, version.Current); err != nil {
			s.writeError(tracked, request, err)
			return
		}
	}
	s.handler.ServeHTTP(tracked, request)
	if tracked.status >= 400 && !tracked.logged {
		failure := model.NewError(model.ErrorProtocol, http.StatusText(tracked.status), false)
		failure.HTTPStatus = tracked.status
		failure.RequestID = requestID
		failure.Operation = request.Method + " " + request.URL.Path
		s.logger.Error("HTTP request rejected", logging.ErrorAttrs(failure)...)
	}
}

func (s *HTTPServer) privateAPIConfiguration(
	writer http.ResponseWriter,
	request *http.Request,
) {
	if s.privateAPI == nil {
		s.writeError(writer, request, model.NewError(
			model.ErrorUnavailable,
			"local probe is unavailable",
			true,
		))
		return
	}
	configuration, err := s.privateAPI.Configuration(request.PathValue("id"))
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	s.writeJSON(writer, http.StatusOK, configuration)
}

func (s *HTTPServer) bootstrap(writer http.ResponseWriter, request *http.Request) {
	view := s.snapshot()
	state := view.state
	serverAddress, err := ServerAddress(state.Settings.OverlayCIDR)
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	hostname, _ := os.Hostname()
	response := map[string]any{
		"hostname":      hostname,
		"nasInfo":       s.nasInfo(request.Context()),
		"serverVersion": version.Current,
		"administrator": strings.EqualFold(
			request.Header.Get("X-Trim-Isadmin"),
			"true",
		),
		"settings":      state.Settings,
		"serverAddress": serverAddress,
		"deviceCount":   len(state.Devices),
	}
	if s.network != nil {
		response["network"] = view.network
	}
	logging.FromContext(request.Context(), s.logger).Info("bootstrap authorization checked",
		"administrator", response["administrator"], "device_count", len(state.Devices))
	s.writeJSON(writer, http.StatusOK, response)
}

func (s *HTTPServer) listDevices(writer http.ResponseWriter, request *http.Request) {
	view := s.snapshot()
	s.writeJSON(writer, http.StatusOK, map[string]any{
		"devices": deviceViews(view, time.Now()),
		"network": view.network,
	})
}

func (s *HTTPServer) deleteDevice(writer http.ResponseWriter, request *http.Request) {
	if err := s.DeleteDevice(request.Context(), request.PathValue("id")); err != nil {
		s.writeError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) adminSnapshot(
	writer http.ResponseWriter,
	request *http.Request,
) {
	value := func() (any, error) {
		view := s.snapshot()
		serverAddress, err := ServerAddress(view.state.Settings.OverlayCIDR)
		if err != nil {
			return nil, err
		}
		return adminSnapshot{
			ServerVersion:         version.Current,
			CloudflareTCPModule:   cftcp.ManualLoadState(),
			CloudflareTCPBootLoad: cftcp.BootLoadEnabled(),
			CloudflareTest:        s.cfLastTest.Load(),
			Cloudflare:            view.cloudflare,
			Settings:              view.state.Settings,
			ServerAddress:         serverAddress,
			Devices:               deviceViews(view, time.Now()),
			Network:               view.network,
		}, nil
	}
	if request.URL.Query().Get("watch") != "1" {
		snapshot, err := value()
		if err != nil {
			s.writeError(writer, request, err)
			return
		}
		s.writeJSON(writer, http.StatusOK, snapshot)
		return
	}
	s.writeWatchJSON(
		writer,
		request,
		s.adminChanges,
		adminSnapshotCursor,
		value,
		func(changed bool, cursor string, current any) any {
			response := map[string]any{
				"changed": changed,
				"cursor":  cursor,
			}
			if changed {
				response["snapshot"] = current
			}
			return response
		},
	)
}

func (s *HTTPServer) createDevice(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}
	if err := decodeBody(request, &input); err != nil {
		s.writeError(writer, request, err)
		return
	}
	result, created, err := s.RegisterDevice(
		request.Context(),
		input.Name,
		input.PublicKey,
	)
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	statusCode := http.StatusOK
	if created {
		statusCode = http.StatusCreated
	}
	s.writeJSON(writer, statusCode, result)
}

func (s *HTTPServer) activateDeviceLink(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ActivateLink string `json:"activateLink"`
	}
	if err := decodeBody(request, &input); err != nil {
		s.writeError(writer, request, err)
		return
	}
	if input.ActivateLink != "cloudflare" {
		s.writeError(writer, request, model.NewError(model.ErrorInvalidArgument, "unsupported link activation", false))
		return
	}
	configuration, err := s.ActivateCloudflare(request.PathValue("id"))
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	s.writeJSON(writer, http.StatusOK, configuration)
}

func (s *HTTPServer) deviceConfiguration(
	writer http.ResponseWriter,
	request *http.Request,
) {
	if s.network == nil {
		s.writeError(writer, request, model.NewError(
			model.ErrorUnavailable,
			"server network is unavailable",
			true,
		))
		return
	}
	deviceID := request.PathValue("id")
	value := func() (any, error) {
		return s.clientConfiguration(deviceID)
	}
	if request.URL.Query().Get("watch") != "1" {
		configuration, err := value()
		if err != nil {
			s.writeError(writer, request, err)
			return
		}
		s.writeJSON(writer, http.StatusOK, configuration)
		return
	}
	s.writeWatchJSON(
		writer,
		request,
		s.configChanges,
		valueCursor,
		value,
		func(changed bool, cursor string, current any) any {
			response := map[string]any{
				"changed": changed,
				"cursor":  cursor,
			}
			if changed {
				response["configuration"] = current
			}
			return response
		},
	)
}

func (s *HTTPServer) updateNetworks(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Cloudflare  *model.CloudflareSettings `json:"cloudflare"`
		DNSSuffix   *string                   `json:"dnsSuffix"`
		OverlayCIDR *string                   `json:"overlayCIDR"`
		ListenPort  *uint16                   `json:"listenPort"`
		LANCIDRs    *[]string                 `json:"lanCIDRs"`
	}
	if err := decodeBody(request, &input); err != nil {
		s.writeError(writer, request, err)
		return
	}
	state, err := s.UpdateNetworks(request.Context(), NetworkUpdate{
		Cloudflare:  input.Cloudflare,
		DNSSuffix:   input.DNSSuffix,
		OverlayCIDR: input.OverlayCIDR,
		ListenPort:  input.ListenPort,
		LANCIDRs:    input.LANCIDRs,
	})
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	s.writeJSON(writer, http.StatusOK, state)
}

func (s *HTTPServer) writeError(writer http.ResponseWriter, request *http.Request, err error) {
	writeHTTPError(s.logger, writer, request, err)
}

func (s *HTTPServer) writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	if err := json.NewEncoder(writer).Encode(value); err != nil {
		s.logger.Error("encode HTTP response", "error", err)
	}
}

func (s *HTTPServer) writeWatchJSON(
	writer http.ResponseWriter,
	request *http.Request,
	changes *notify.Change,
	cursorFor func(any) string,
	value func() (any, error),
	response func(bool, string, any) any,
) {
	current, err := value()
	if err != nil {
		s.writeError(writer, request, err)
		return
	}
	after := strings.TrimSpace(request.URL.Query().Get("after"))
	cursor := cursorFor(current)
	if after != "" && after == cursor {
		generation := changes.Current()
		current, err = value()
		if err != nil {
			s.writeError(writer, request, err)
			return
		}
		cursor = cursorFor(current)
		if after == cursor {
			waitContext, cancel := context.WithTimeout(request.Context(), watchTimeout)
			changes.Wait(waitContext, generation)
			cancel()
			current, err = value()
			if err != nil {
				s.writeError(writer, request, err)
				return
			}
			cursor = cursorFor(current)
		}
	}
	writer.Header().Set("Cache-Control", "no-store")
	changed := after == "" || after != cursor
	s.writeJSON(writer, http.StatusOK, response(changed, cursor, current))
}

func adminSnapshotCursor(value any) string {
	snapshot, ok := value.(adminSnapshot)
	if !ok {
		return valueCursor(value)
	}
	snapshot.Network.RefreshedAt = time.Time{}
	return valueCursor(snapshot)
}

func semanticSnapshotCursor(view serverSnapshot) string {
	// Compare connection states at each observation time so keepalive expiry
	// notifies the admin watch even when peer counters have not changed.
	devices := deviceViews(view, view.network.RefreshedAt)
	view.network.RefreshedAt = time.Time{}
	return valueCursor(struct {
		Cloudflare model.CloudflareStatus
		Settings   model.ServerSettings
		Devices    []adminDevice
		Network    model.ServerNetworkSnapshot
	}{
		Cloudflare: view.cloudflare,
		Settings:   view.state.Settings,
		Devices:    devices,
		Network:    view.network,
	})
}

func configurationSnapshotCursor(view serverSnapshot) string {
	return valueCursor(struct {
		Cloudflare model.CloudflareStatus
		State      model.ServerState
		Fresh      bool
		Active     bool
		PublicKey  string
	}{
		Cloudflare: view.cloudflare,
		State:      view.state,
		Fresh:      view.network.Fresh,
		Active:     view.network.Network.Active,
		PublicKey:  view.network.Network.PublicKey,
	})
}

func valueCursor(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *HTTPServer) authenticated(
	administrator bool,
	next http.HandlerFunc,
) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if strings.TrimSpace(request.Header.Get("X-Trim-Userid")) == "" {
			s.writeError(writer, request, model.NewError(
				model.ErrorAuthRequired,
				"authenticated user is required",
				false,
			))
			return
		}
		if administrator &&
			!strings.EqualFold(request.Header.Get("X-Trim-Isadmin"), "true") {
			s.writeError(writer, request, model.NewError(
				model.ErrorPermissionDenied,
				"administrator access is required",
				false,
			))
			return
		}
		next(writer, request)
	}
}

func decodeBody(request *http.Request, destination any) error {
	return decodeBodyBounded(request, destination, maxRequestBody)
}
func decodeBodyBounded(request *http.Request, destination any, limit int64) error {
	data, err := io.ReadAll(io.LimitReader(request.Body, limit+1))
	if err != nil {
		return model.WrapError(
			model.ErrorInvalidArgument,
			"read request body",
			false,
			err,
		)
	}
	if int64(len(data)) > limit {
		return model.NewError(
			model.ErrorInvalidArgument,
			"request body is too large",
			false,
		)
	}
	if len(data) == 0 {
		return model.NewError(
			model.ErrorInvalidArgument,
			"request body is required",
			false,
		)
	}
	if err := model.DecodeStrict(data, destination); err != nil {
		return model.WrapError(
			model.ErrorInvalidArgument,
			"invalid request body",
			false,
			err,
		)
	}
	return nil
}

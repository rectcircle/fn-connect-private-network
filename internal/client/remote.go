package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

const gatewayApplicationPath = "/app/fncpn"
const maxRemoteResponseSize = 256 * 1024

type Bootstrap struct {
	ServerVersion string                      `json:"serverVersion"`
	Administrator bool                        `json:"administrator"`
	Settings      model.ServerSettings        `json:"settings"`
	ServerAddress string                      `json:"serverAddress"`
	DeviceCount   int                         `json:"deviceCount"`
	Network       model.ServerNetworkSnapshot `json:"network"`
}

type RemoteClient struct {
	mu         sync.Mutex
	baseURL    *url.URL
	httpClient *http.Client
	cookies    *cookieSet
	onCookies  func([]Cookie) error
}

func NewRemoteClient(
	baseURL string,
	cookies []Cookie,
	httpClient *http.Client,
	onCookies func([]Cookie) error,
) (*RemoteClient, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" {
		return nil, fmt.Errorf("invalid server URL %q", baseURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	cloned := *httpClient
	if cloned.Transport == nil {
		cloned.Transport = newFNOSTransport(nil)
	}
	// A login redirect is not an API response. Do not forward NAS cookies to it.
	cloned.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cloned.Jar = nil
	cookieSet, err := newCookieSet(cookies)
	if err != nil {
		return nil, fmt.Errorf("initialize cookie jar: %w", err)
	}
	return &RemoteClient{
		baseURL:    parsed,
		httpClient: &cloned,
		cookies:    cookieSet,
		onCookies:  onCookies,
	}, nil
}

func DefaultRemoteURL(fnID string) (string, error) {
	normalized, err := normalizeFNID(fnID)
	if err != nil {
		return "", err
	}
	return "https://" + normalized + ".fnos.net" + gatewayApplicationPath, nil
}

// CheckVersion uses a stable endpoint independently of business configuration.
func (c *RemoteClient) CheckVersion(ctx context.Context) error {
	var identity struct {
		ServerVersion string `json:"serverVersion"`
	}
	if err := c.call(ctx, http.MethodGet, "/version", nil, &identity); err != nil {
		if failure := model.AsError(err); failure.HTTPStatus == http.StatusNotFound &&
			(failure.Code == model.ErrorNotFound || failure.Code == model.ErrorUnavailable) {
			e := model.PublicError(err)
			e.Code, e.Retryable = model.ErrorServerUnavailable, false
			e.Message = "FnCPN server endpoint is missing; install or start FnCPN on fnOS, then connect again"
			return e
		}
		if model.AsError(err).Code == model.ErrorProtocol {
			e := model.PublicError(err)
			e.Operation = "version.check"
			return e
		}
		return err
	}
	return version.Check(version.Current, identity.ServerVersion)
}

func (c *RemoteClient) Bootstrap(ctx context.Context) (Bootstrap, error) {
	var result Bootstrap
	if err := c.CheckVersion(ctx); err != nil {
		return result, err
	}
	err := c.call(ctx, http.MethodGet, "/api/v1/bootstrap", nil, &result)
	if err == nil {
		err = version.Check(version.Current, result.ServerVersion)
	}
	return result, err
}

func (c *RemoteClient) RegisterDevice(
	ctx context.Context,
	name string,
	publicKey string,
) (model.DeviceRegistration, error) {
	var result model.DeviceRegistration
	err := c.call(ctx, http.MethodPost, "/api/v1/devices", struct {
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}{Name: name, PublicKey: publicKey}, &result)
	return result, err
}

func (c *RemoteClient) Configuration(
	ctx context.Context,
	deviceID string,
) (model.ClientConfiguration, error) {
	var result model.ClientConfiguration
	err := c.call(
		ctx,
		http.MethodGet,
		"/api/v1/devices/"+url.PathEscape(deviceID)+"/config",
		nil,
		&result,
	)
	return result, err
}

func (c *RemoteClient) ActivateCloudflare(ctx context.Context, deviceID string) (model.ClientConfiguration, error) {
	var result model.ClientConfiguration
	err := c.call(ctx, http.MethodPost, "/api/v1/devices/"+url.PathEscape(deviceID)+"/config",
		struct {
			ActivateLink string `json:"activateLink"`
		}{ActivateLink: "cloudflare"}, &result)
	return result, err
}

func (c *RemoteClient) WatchConfiguration(
	ctx context.Context,
	deviceID string,
	cursor string,
) (ConfigurationWatchResult, error) {
	requestPath := "/api/v1/devices/" + url.PathEscape(deviceID) + "/config"
	query := url.Values{"watch": []string{"1"}}
	if cursor != "" {
		query.Set("after", cursor)
	}
	var result ConfigurationWatchResult
	err := c.callQuery(
		ctx,
		http.MethodGet,
		requestPath,
		nil,
		&result,
		query,
		30*time.Second,
	)
	if err != nil {
		return ConfigurationWatchResult{}, err
	}
	if result.Cursor == "" {
		return ConfigurationWatchResult{}, model.WithOperation(model.NewError(
			model.ErrorProtocol, "server configuration watch cursor is required", false), "configuration.watch")
	}
	return result, nil
}

// PrivateAPIConfiguration uses the historical v1 local-probe URL and JSON shape.
// Endpoints serve the shared private API; Key is used only for identity probes.
func (c *RemoteClient) PrivateAPIConfiguration(
	ctx context.Context,
	deviceID string,
) (model.PrivateAPIConfiguration, error) {
	var result model.PrivateAPIConfiguration
	err := c.call(
		ctx,
		http.MethodGet,
		"/api/v1/devices/"+url.PathEscape(deviceID)+"/local-probe",
		nil,
		&result,
	)
	return result, err
}

func (c *RemoteClient) call(
	ctx context.Context,
	method string,
	requestPath string,
	body any,
	result any,
) error {
	return c.callQuery(ctx, method, requestPath, body, result, nil, 0)
}

func (c *RemoteClient) callQuery(
	ctx context.Context,
	method string,
	requestPath string,
	body any,
	result any,
	query url.Values,
	minimumTimeout time.Duration,
) error {
	request := func() error {
		response, err := c.do(ctx, method, requestPath, body, query, minimumTimeout)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if result == nil {
			return nil
		}
		return decodeResponse(response, result)
	}
	c.mu.Lock()
	before := c.cookies.Records()
	c.mu.Unlock()
	err := request()
	if err == nil || model.AsError(err).Code != model.ErrorAuthRequired {
		return err
	}
	c.mu.Lock()
	after := c.cookies.Records()
	c.mu.Unlock()
	// Retry only a definite authentication rejection that also renewed credentials.
	if len(after) > 0 && !slices.Equal(before, after) {
		return request()
	}
	return err
}

func (c *RemoteClient) do(
	ctx context.Context,
	method string,
	requestPath string,
	body any,
	query url.Values,
	minimumTimeout time.Duration,
) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	target := *c.baseURL
	target.Path = path.Join(c.baseURL.Path, requestPath)
	target.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-FnCPN-Client-Version", version.Current)
	c.addCookies(request)
	httpClient := c.httpClient
	if minimumTimeout > 0 &&
		httpClient.Timeout > 0 &&
		httpClient.Timeout < minimumTimeout {
		cloned := *httpClient
		cloned.Timeout = minimumTimeout
		httpClient = &cloned
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, model.WithOperation(model.NormalizeError(
			err,
			model.ErrorUnavailable,
			"server configuration is unavailable",
			true,
		), method+" "+model.SafeURL(target.String()))
	}
	cookieErr := c.captureCookies(response)
	if cookieErr != nil {
		response.Body.Close()
		failure := model.WithOperation(cookieErr, "credentials.save_response")
		failure.HTTPStatus = response.StatusCode
		return nil, failure
	}
	if serverVersion := response.Header.Get("X-FnCPN-Version"); serverVersion != "" {
		if err := version.Check(version.Current, serverVersion); err != nil {
			response.Body.Close()
			return nil, err
		}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		err := HTTPResponseError(response, responseOperation(response), nil)
		response.Body.Close()
		return nil, err
	}
	return response, nil
}

func (c *RemoteClient) addCookies(request *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cookie := range c.cookies.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
}

func (c *RemoteClient) captureCookies(response *http.Response) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.cookies.ApplyResponse(response) {
		return nil
	}
	if c.onCookies != nil {
		return c.onCookies(c.cookies.Records())
	}
	return nil
}

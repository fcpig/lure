package arena

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lure.local/server/internal/deploymentplan"
)

var (
	ErrNotFound      = errors.New("arena instance not found")
	ErrNotConfigured = errors.New("arena provider is not configured")
)

// SupportedProxyMethods is deliberately a closed set. Challenge authors can
// declare which REST methods their isolated service needs, but cannot turn the
// platform proxy into a tunnel for arbitrary HTTP extension methods.
var SupportedProxyMethods = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

func IsSupportedProxyMethod(value string) bool {
	method := strings.ToUpper(strings.TrimSpace(value))
	for _, allowed := range SupportedProxyMethods {
		if method == allowed {
			return true
		}
	}
	return false
}

type InstanceSpec struct {
	ID           string
	Image        string
	ImageDigest  string
	ExposedPort  int
	CPUDeciCores int
	MemoryMB     int
	StorageMB    int
	NetworkMode  string
	Environment  map[string]string
	Labels       map[string]string
	Lifetime     time.Duration
	// RuntimeTemplate selects one audited mounting and startup contract. The
	// value is always derived by the server, never copied from a browser image
	// or command field.
	RuntimeTemplate string
	AssetFileName   string
	AssetContent    string
	// StaticHTML is mounted as /usr/share/nginx/html/index.html when present.
	// Kept for compatibility with small providers while callers migrate to the
	// generic audited asset fields above.
	StaticHTML string
}

type InstanceHandle struct {
	ID          string    `json:"id"`
	ProviderRef string    `json:"providerRef"`
	Status      string    `json:"status"`
	EntryURL    string    `json:"entryUrl,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// KubernetesOptions contains only the deployment details needed by the arena
// runtime. The production provider uses the in-cluster ServiceAccount on
// Sealos; it does not need a Docker socket or a Sealos-specific SDK.
type KubernetesOptions struct {
	// KubeconfigData is decoded from the ignored ARENA_KUBECONFIG_B64 value.
	// Empty means use the in-cluster ServiceAccount when Lure itself runs on
	// Sealos; no credential file is materialized on disk.
	KubeconfigData  []byte
	Namespace       string
	DeploymentID    string
	ImageRegistry   string
	ImagePullSecret string
	ServiceAccount  string
	StartupTimeout  time.Duration
}

func (options KubernetesOptions) validate() error {
	if options.Namespace == "" {
		return errors.New("arena Kubernetes namespace must not be empty")
	}
	if options.DeploymentID == "" {
		return errors.New("arena Kubernetes deployment ID must not be empty")
	}
	if options.StartupTimeout <= 0 {
		return errors.New("arena Kubernetes startup timeout must be positive")
	}
	return nil
}

// InstanceContentURL keeps static challenge pages on the Lure origin. The
// backend fetches the page through Kubernetes' authenticated Service proxy, so
// each short-lived Pod does not need its own public DNS record or TLS
// certificate.
func InstanceContentURL(instanceID string) string {
	return "/api/v1/arena/instances/" + url.PathEscape(instanceID) + "/content"
}

// InstanceEntryURL returns the student-facing URL for a running environment.
// Dynamic Python exercises open the proxied application itself. Teacher custom
// images use the wrapper so the platform's lifecycle-close script is loaded
// without allowing the image to read platform cookies.
func InstanceEntryURL(instanceID, runtimeTemplate string) string {
	base := "/api/v1/arena/instances/" + url.PathEscape(instanceID)
	if runtimeTemplate == deploymentplan.RuntimeBasicWeb || runtimeTemplate == deploymentplan.RuntimeFileDownload {
		return base + "/proxy/"
	}
	if runtimeTemplate == deploymentplan.RuntimeCustomImage {
		return base + "/content"
	}
	return base + "/content"
}

// ContentProvider is optional so small test providers only concerned with the
// lifecycle contract do not need to implement HTTP forwarding.
type ContentProvider interface {
	FetchContent(context.Context, string) ([]byte, error)
}

type HTTPRequest struct {
	Method      string
	Path        string
	RawQuery    string
	ContentType string
	Body        io.Reader
}

type HTTPResponse struct {
	StatusCode  int
	ContentType string
	Body        []byte
}

// HTTPProxyProvider is implemented by providers that can relay a bounded HTTP
// request to an internal challenge Service. Platform authentication headers
// and cookies are deliberately absent from the request contract.
type HTTPProxyProvider interface {
	ProxyHTTP(context.Context, string, HTTPRequest) (HTTPResponse, error)
}

// Provider is intentionally independent from any specific cloud vendor.
// Business services depend on this contract instead of Docker or Kubernetes APIs.
type Provider interface {
	Name() string
	// ReferenceForInstance returns the stable provider resource name before
	// creation, allowing the database reservation to own cleanup immediately.
	ReferenceForInstance(string) string
	Create(context.Context, InstanceSpec) (InstanceHandle, error)
	Inspect(context.Context, string) (InstanceHandle, error)
	Delete(context.Context, string) error
	Health(context.Context) error
}

// Package compare holds the encoding/json benchmarks that go1.26.5 and
// go1.27rc1 both compile and run, so benchstat can attribute the difference to
// the engine swap underneath encoding/json rather than to a source change.
//
// Constraints this package lives under:
//
//   - It imports encoding/json (the v1 API) and nothing else from the json
//     family. encoding/json/v2 and encoding/json/jsontext do not exist in
//     go1.26.5, so importing either would make the baseline side unbuildable.
//   - Its go.mod says `go 1.26`. rc1 still applies the v2 engine to such a
//     module, because internal/godebugs in rc1 carries no `Changed:` entry for
//     json, so there is no language-version gate to trip.
//   - Every payload is built from fixed tables, with no clock, no RNG and no
//     map iteration order leaking into the encoded bytes. Both toolchains must
//     encode the same document or the comparison is meaningless.
//
// The three shapes are chosen because they stress different parts of the
// encoder and decoder:
//
//	status_flat     one small object of scalars: per-call overhead dominates
//	config_nested   a deep configuration tree: pointer chasing and reflection
//	logbatch_array  a long homogeneous array: throughput on the hot loop
package compare

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ---------------------------------------------------------------------------
// Shape 1: small flat struct.
//
// A health endpoint response. Nine scalar fields, no nesting. This is the
// shape service meshes and load balancers poll several times a second, so its
// per-call cost matters more than its throughput.
// ---------------------------------------------------------------------------

// ServiceStatus is what an internal /healthz endpoint returns.
type ServiceStatus struct {
	Service     string  `json:"service"`
	Version     string  `json:"version"`
	Commit      string  `json:"commit"`
	Healthy     bool    `json:"healthy"`
	UptimeSecs  int64   `json:"uptime_seconds"`
	Region      string  `json:"region"`
	Replicas    int     `json:"replicas"`
	LoadAverage float64 `json:"load_average"`
	CheckedAt   string  `json:"checked_at"`
}

// NewServiceStatus builds the flat payload. The timestamp is a fixed string
// rather than time.Now so two builds produce identical bytes.
func NewServiceStatus() ServiceStatus {
	return ServiceStatus{
		Service:     "checkout-api",
		Version:     "4.11.2",
		Commit:      "9f1c4ad3e2b78c05a6d1f4e9b3c2a7d8e5f60912",
		Healthy:     true,
		UptimeSecs:  1_284_907,
		Region:      "eu-west-1",
		Replicas:    12,
		LoadAverage: 0.87,
		CheckedAt:   "2026-06-18T09:41:07Z",
	}
}

// ---------------------------------------------------------------------------
// Shape 2: deeply nested struct.
//
// A deployment manifest. Eight levels of nesting once the header slice inside
// the liveness probe is counted, with pointers, slices and a map along the way.
// Reflection-heavy: the encoder cannot flatten this into one tight loop.
// ---------------------------------------------------------------------------

// DeploymentConfig is the root of the nested payload.
type DeploymentConfig struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Metadata   ObjectMetadata `json:"metadata"`
	Spec       DeploymentSpec `json:"spec"`
}

// ObjectMetadata carries the labels and annotations every manifest has.
// Both maps are encoded with sorted keys by encoding/json, so they do not
// introduce ordering nondeterminism.
type ObjectMetadata struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

// DeploymentSpec is level two.
type DeploymentSpec struct {
	Replicas int             `json:"replicas"`
	Strategy RolloutStrategy `json:"strategy"`
	Template PodTemplate     `json:"template"`
}

// RolloutStrategy holds an optional pointer, so the encoder has to branch.
type RolloutStrategy struct {
	Type          string         `json:"type"`
	RollingUpdate *RollingUpdate `json:"rollingUpdate,omitempty"`
}

// RollingUpdate is only present for the RollingUpdate strategy type.
type RollingUpdate struct {
	MaxSurge       string `json:"maxSurge"`
	MaxUnavailable string `json:"maxUnavailable"`
}

// PodTemplate is level three.
type PodTemplate struct {
	ServiceAccount string      `json:"serviceAccountName"`
	Containers     []Container `json:"containers"`
	Volumes        []Volume    `json:"volumes"`
}

// Container is level four and the widest type in the tree.
type Container struct {
	Name         string          `json:"name"`
	Image        string          `json:"image"`
	Command      []string        `json:"command,omitempty"`
	Env          []EnvVar        `json:"env"`
	Ports        []ContainerPort `json:"ports"`
	Resources    ResourceLimits  `json:"resources"`
	Probes       ProbeSet        `json:"probes"`
	VolumeMounts []VolumeMount   `json:"volumeMounts"`
}

// EnvVar is a plain name/value pair, repeated enough to matter.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ContainerPort is a small struct inside a slice inside a struct.
type ContainerPort struct {
	Name     string `json:"name"`
	Port     int    `json:"containerPort"`
	Protocol string `json:"protocol"`
}

// ResourceLimits nests two identical sub-objects.
type ResourceLimits struct {
	Requests ResourceQuantity `json:"requests"`
	Limits   ResourceQuantity `json:"limits"`
}

// ResourceQuantity is level six under Container.
type ResourceQuantity struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// ProbeSet holds two optional pointers to the deepest type in the tree.
type ProbeSet struct {
	Liveness  *HTTPProbe `json:"liveness,omitempty"`
	Readiness *HTTPProbe `json:"readiness,omitempty"`
	Startup   *HTTPProbe `json:"startup,omitempty"`
}

// HTTPProbe is level six, and its Headers field pushes the tree to level eight.
type HTTPProbe struct {
	Path                string        `json:"path"`
	Port                int           `json:"port"`
	Scheme              string        `json:"scheme"`
	Headers             []ProbeHeader `json:"httpHeaders"`
	InitialDelaySeconds int           `json:"initialDelaySeconds"`
	PeriodSeconds       int           `json:"periodSeconds"`
	FailureThreshold    int           `json:"failureThreshold"`
}

// ProbeHeader is the deepest struct in the payload.
type ProbeHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// VolumeMount and Volume add breadth beside the deep branch.
type VolumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly"`
}

// Volume carries an optional secret reference.
type Volume struct {
	Name   string        `json:"name"`
	Secret *SecretSource `json:"secret,omitempty"`
}

// SecretSource names a secret and the mode it is mounted with.
type SecretSource struct {
	SecretName  string `json:"secretName"`
	DefaultMode int    `json:"defaultMode"`
}

// NewDeploymentConfig builds the nested payload from fixed values.
func NewDeploymentConfig() DeploymentConfig {
	// probeFor returns a probe with a distinct path per container, so the two
	// containers do not share a pointer and the encoder walks both branches.
	probeFor := func(path string, delay int) *HTTPProbe {
		return &HTTPProbe{
			Path:   path,
			Port:   8080,
			Scheme: "HTTP",
			Headers: []ProbeHeader{
				{Name: "X-Probe-Source", Value: "kubelet"},
				{Name: "Accept", Value: "application/json"},
				{Name: "X-Request-Id", Value: "probe-" + path},
			},
			InitialDelaySeconds: delay,
			PeriodSeconds:       10,
			FailureThreshold:    3,
		}
	}

	return DeploymentConfig{
		APIVersion: "apps/v1",
		Kind:       "Deployment",
		Metadata: ObjectMetadata{
			Name:      "checkout-api",
			Namespace: "payments",
			Labels: map[string]string{
				"app.kubernetes.io/name":       "checkout-api",
				"app.kubernetes.io/component":  "api",
				"app.kubernetes.io/managed-by": "argocd",
				"team":                         "payments-platform",
			},
			Annotations: map[string]string{
				"deployment.kubernetes.io/revision": "47",
				"argocd.argoproj.io/sync-wave":      "2",
			},
		},
		Spec: DeploymentSpec{
			Replicas: 12,
			Strategy: RolloutStrategy{
				Type: "RollingUpdate",
				RollingUpdate: &RollingUpdate{
					MaxSurge:       "25%",
					MaxUnavailable: "0",
				},
			},
			Template: PodTemplate{
				ServiceAccount: "checkout-api",
				Containers: []Container{
					{
						Name:    "api",
						Image:   "registry.internal/payments/checkout-api:4.11.2",
						Command: []string{"/usr/local/bin/checkout-api", "--config=/etc/checkout/config.yaml"},
						Env: []EnvVar{
							{Name: "GOMAXPROCS", Value: "4"},
							{Name: "LOG_LEVEL", Value: "info"},
							{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: "http://otel-collector.observability:4317"},
							{Name: "DATABASE_URL", Value: "postgres://checkout@pg-primary.payments:5432/checkout?sslmode=verify-full"},
						},
						Ports: []ContainerPort{
							{Name: "http", Port: 8080, Protocol: "TCP"},
							{Name: "metrics", Port: 9090, Protocol: "TCP"},
						},
						Resources: ResourceLimits{
							Requests: ResourceQuantity{CPU: "500m", Memory: "512Mi"},
							Limits:   ResourceQuantity{CPU: "2", Memory: "2Gi"},
						},
						Probes: ProbeSet{
							Liveness:  probeFor("/healthz", 15),
							Readiness: probeFor("/readyz", 5),
						},
						VolumeMounts: []VolumeMount{
							{Name: "config", MountPath: "/etc/checkout", ReadOnly: true},
							{Name: "tls", MountPath: "/etc/tls", ReadOnly: true},
						},
					},
					{
						Name:  "otel-sidecar",
						Image: "registry.internal/observability/otel-agent:0.104.0",
						Env: []EnvVar{
							{Name: "OTEL_SERVICE_NAME", Value: "checkout-api"},
						},
						Ports: []ContainerPort{
							{Name: "otlp", Port: 4317, Protocol: "TCP"},
						},
						Resources: ResourceLimits{
							Requests: ResourceQuantity{CPU: "50m", Memory: "64Mi"},
							Limits:   ResourceQuantity{CPU: "200m", Memory: "256Mi"},
						},
						Probes: ProbeSet{
							Readiness: probeFor("/otel-ready", 3),
						},
						VolumeMounts: []VolumeMount{
							{Name: "config", MountPath: "/etc/otel", ReadOnly: true},
						},
					},
				},
				Volumes: []Volume{
					{Name: "config"},
					{Name: "tls", Secret: &SecretSource{SecretName: "checkout-api-tls", DefaultMode: 420}},
				},
			},
		},
	}
}

// ---------------------------------------------------------------------------
// Shape 3: large array.
//
// A batch of access log entries, the shape a log shipper posts to an ingest
// endpoint. One outer object, one long homogeneous array, ten scalar fields per
// element. This is the shape where per-element encoder cost dominates.
// ---------------------------------------------------------------------------

// LogBatchEntries is how many entries the large-array payload carries. 512 is
// large enough that per-element cost dominates and small enough that the
// encoded document stays around 100 KB and fits comfortably in L2.
const LogBatchEntries = 512

// LogBatch is one POST body from a log shipper.
type LogBatch struct {
	Source  string     `json:"source"`
	Host    string     `json:"host"`
	Entries []LogEntry `json:"entries"`
}

// LogEntry is one structured access log line.
type LogEntry struct {
	Timestamp  string  `json:"ts"`
	Level      string  `json:"level"`
	Message    string  `json:"msg"`
	TraceID    string  `json:"trace_id"`
	SpanID     string  `json:"span_id"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	StatusCode int     `json:"status"`
	DurationMS float64 `json:"duration_ms"`
	BytesOut   int64   `json:"bytes_out"`
}

// Fixed tables. Entries cycle through these by index, so the payload varies
// field to field without any randomness.
var (
	logLevels  = []string{"info", "info", "info", "warn", "error", "debug"}
	logMethods = []string{"GET", "POST", "GET", "PUT", "DELETE", "PATCH"}
	logPaths   = []string{
		"/v1/checkout/sessions",
		"/v1/checkout/sessions/{id}",
		"/v1/payment_intents",
		"/v1/payment_intents/{id}/confirm",
		"/v1/refunds",
		"/healthz",
		"/v1/customers/{id}/payment_methods",
	}
	logStatuses = []int{200, 200, 200, 201, 204, 400, 404, 409, 500, 503}
)

// NewLogBatch builds an n-entry batch. Every field is derived from the index,
// so the result is byte-identical on any machine and any Go version.
func NewLogBatch(n int) LogBatch {
	entries := make([]LogEntry, n)
	for i := range entries {
		status := logStatuses[i%len(logStatuses)]
		method := logMethods[i%len(logMethods)]
		path := logPaths[i%len(logPaths)]

		// A realistic message: successful requests log the route, failures log
		// the reason, so the string lengths vary the way real batches do.
		msg := method + " " + path + " completed"
		if status >= 400 {
			msg = method + " " + path + " failed: upstream returned " + fmt.Sprint(status)
		}

		entries[i] = LogEntry{
			// Second-resolution timestamps walking forward from a fixed instant.
			Timestamp:  fmt.Sprintf("2026-06-18T09:%02d:%02dZ", (i/60)%60, i%60),
			Level:      logLevels[i%len(logLevels)],
			Message:    msg,
			TraceID:    fmt.Sprintf("%032x", uint64(0x5f1c4ad3e2b78c05)+uint64(i)),
			SpanID:     fmt.Sprintf("%016x", uint64(0xa6d1f4e9b3c2a7d8)+uint64(i)),
			Method:     method,
			Path:       path,
			StatusCode: status,
			// Durations spread over a plausible range without an RNG.
			DurationMS: float64((i*37)%1900)/10 + 0.4,
			BytesOut:   int64((i*211)%8192 + 128),
		}
	}
	return LogBatch{
		Source:  "checkout-api",
		Host:    "ip-10-42-7-19.eu-west-1.compute.internal",
		Entries: entries,
	}
}

// ---------------------------------------------------------------------------
// Encoded forms.
//
// The unmarshal benchmarks need bytes, and encoding them once at init keeps
// that cost out of the measured loop. mustMarshal panics rather than returning
// an error because a failure here means the package is broken, not the input.
// ---------------------------------------------------------------------------

var (
	// StatusJSON is the encoded small flat payload.
	StatusJSON = mustMarshal(NewServiceStatus())
	// ConfigJSON is the encoded deeply nested payload.
	ConfigJSON = mustMarshal(NewDeploymentConfig())
	// LogBatchJSON is the encoded large array payload.
	LogBatchJSON = mustMarshal(NewLogBatch(LogBatchEntries))
)

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic("compare: encoding a fixed payload failed: " + err.Error())
	}
	return b
}

// RepeatedLogBatchJSON returns n concatenated log batch documents separated by
// newlines, the shape a streaming decoder reads. Built on demand so it does not
// sit in memory for benchmarks that do not use it.
func RepeatedLogBatchJSON(n int) []byte {
	var sb strings.Builder
	sb.Grow((len(LogBatchJSON) + 1) * n)
	for range n {
		sb.Write(LogBatchJSON)
		sb.WriteByte('\n')
	}
	return []byte(sb.String())
}

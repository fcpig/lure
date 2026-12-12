package arena

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	networkingclient "k8s.io/client-go/kubernetes/typed/networking/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
)

const (
	managedLabel          = "lure.managed"
	instanceLabel         = "lure.instance"
	deploymentLabel       = "lure.deployment"
	runtimeDeadlineBuffer = 5 * time.Minute

	startupLogTailLines = 80
	startupLogLimit     = 8 << 10
)

// KubernetesProvider creates one Pod and internal Service per arena instance.
// All names are derived from the database instance ID, so cleanup remains
// deterministic after an API restart. Student traffic is relayed through the
// standard Kubernetes Service proxy; no per-instance public Ingress is needed.
type KubernetesProvider struct {
	core       coreclient.CoreV1Interface
	networking networkingclient.NetworkingV1Interface
	options    KubernetesOptions
	now        func() time.Time
}

func NewKubernetesProvider(options KubernetesOptions) (*KubernetesProvider, error) {
	options.DeploymentID = strings.TrimSpace(options.DeploymentID)
	if options.DeploymentID == "" {
		return nil, errors.New("arena Kubernetes deployment ID must not be empty")
	}
	if problems := utilvalidation.IsValidLabelValue(options.DeploymentID); len(problems) > 0 {
		return nil, fmt.Errorf("arena Kubernetes deployment ID must be a valid label value: %s", strings.Join(problems, "; "))
	}
	var config *rest.Config
	var err error
	if len(options.KubeconfigData) > 0 {
		rawConfig, loadErr := clientcmd.Load(options.KubeconfigData)
		if loadErr != nil {
			return nil, fmt.Errorf("parse Kubernetes config from environment: %w", loadErr)
		}
		clientConfig := clientcmd.NewDefaultClientConfig(*rawConfig, &clientcmd.ConfigOverrides{})
		config, err = clientConfig.ClientConfig()
		if err == nil && strings.TrimSpace(options.Namespace) == "" {
			options.Namespace, _, err = clientConfig.Namespace()
		}
	} else {
		config, err = rest.InClusterConfig()
		if err == nil && strings.TrimSpace(options.Namespace) == "" {
			if raw, readErr := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); readErr == nil {
				options.Namespace = strings.TrimSpace(string(raw))
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load Kubernetes config: %w", err)
	}
	if err := options.validate(); err != nil {
		return nil, err
	}
	core, err := coreclient.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes core client: %w", err)
	}
	networking, err := networkingclient.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes networking client: %w", err)
	}
	return newKubernetesProvider(core, options, networking), nil
}

func newKubernetesProvider(core coreclient.CoreV1Interface, options KubernetesOptions, networking ...networkingclient.NetworkingV1Interface) *KubernetesProvider {
	provider := &KubernetesProvider{core: core, options: options, now: time.Now}
	if len(networking) > 0 {
		provider.networking = networking[0]
	}
	return provider
}

func (provider *KubernetesProvider) Name() string { return "kubernetes" }

func (provider *KubernetesProvider) ReferenceForInstance(instanceID string) string {
	return resourceName(instanceID)
}

func (provider *KubernetesProvider) Create(ctx context.Context, spec InstanceSpec) (InstanceHandle, error) {
	if strings.TrimSpace(spec.Image) == "" || spec.ExposedPort <= 0 {
		return InstanceHandle{}, fmt.Errorf("%w: image and exposed port are required", ErrNotConfigured)
	}
	// A browser disconnect must not decide the lifetime of a reserved
	// challenge. The database state machine owns that lifetime; this provider
	// owns only one bounded start attempt, including the resource creation and
	// readiness observation that follow.
	startupCtx, cancelStartup := context.WithTimeout(context.WithoutCancel(ctx), provider.options.StartupTimeout)
	defer cancelStartup()

	name := provider.ReferenceForInstance(spec.ID)
	if existing, err := provider.core.Pods(provider.options.Namespace).Get(startupCtx, name, metav1.GetOptions{}); err == nil {
		if !provider.owns(existing.Labels) || existing.Labels[instanceLabel] != spec.ID {
			return InstanceHandle{}, fmt.Errorf("arena pod name %q is already used by another deployment", name)
		}
		if err := provider.Delete(startupCtx, name); err != nil {
			return InstanceHandle{}, fmt.Errorf("remove stale arena pod: %w", err)
		}
	} else if !apierrors.IsNotFound(err) {
		return InstanceHandle{}, fmt.Errorf("inspect stale arena pod: %w", err)
	}

	labels := make(map[string]string, len(spec.Labels)+3)
	for key, value := range spec.Labels {
		labels[key] = value
	}
	// Provider-owned identity labels are authoritative and cannot be
	// overridden by a challenge specification.
	labels[managedLabel] = "true"
	labels[instanceLabel] = spec.ID
	labels[deploymentLabel] = provider.options.DeploymentID

	// Dependencies are created before the Pod; cleanup removes the exact
	// deterministic resource set if any later startup step fails.
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = provider.Delete(cleanupCtx, name)
	}
	var err error
	var secret *corev1.Secret
	if _, hasFlag := spec.Environment["LURE_FLAG"]; hasFlag {
		secret, err = provider.core.Secrets(provider.options.Namespace).Create(startupCtx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: provider.options.Namespace, Labels: labels},
			Type:       corev1.SecretTypeOpaque,
			StringData: map[string]string{"LURE_FLAG": spec.Environment["LURE_FLAG"]},
		}, metav1.CreateOptions{})
		if err != nil {
			return InstanceHandle{}, fmt.Errorf("create arena secret: %w", err)
		}
	}
	assetData, err := runtimeAssetData(spec)
	if err != nil {
		cleanup()
		return InstanceHandle{}, err
	}
	var configMap *corev1.ConfigMap
	if len(assetData) > 0 {
		configMap, err = provider.core.ConfigMaps(provider.options.Namespace).Create(startupCtx, &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: provider.options.Namespace, Labels: labels},
			Data:       assetData,
		}, metav1.CreateOptions{})
		if err != nil {
			cleanup()
			return InstanceHandle{}, fmt.Errorf("create arena runtime config: %w", err)
		}
	}
	if provider.networking == nil {
		cleanup()
		return InstanceHandle{}, fmt.Errorf("%w: network policy client is required", ErrNotConfigured)
	}
	networkPolicy := provider.networkPolicy(spec, name, labels)
	if _, err := provider.networking.NetworkPolicies(provider.options.Namespace).Create(startupCtx, networkPolicy, metav1.CreateOptions{}); err != nil {
		cleanup()
		return InstanceHandle{}, fmt.Errorf("create arena network isolation policy: %w", err)
	}
	pod, err := provider.core.Pods(provider.options.Namespace).Create(startupCtx, provider.pod(spec, name, labels), metav1.CreateOptions{})
	if err != nil {
		cleanup()
		return InstanceHandle{}, fmt.Errorf("create arena pod: %w", err)
	}
	if pod.UID == "" {
		cleanup()
		return InstanceHandle{}, errors.New("create arena pod: Kubernetes returned an empty UID")
	}
	ownerReference := podOwnerReference(pod)
	if err := provider.attachPodOwner(startupCtx, ownerReference, secret, configMap, networkPolicy); err != nil {
		cleanup()
		return InstanceHandle{}, err
	}
	service := provider.service(spec, name, labels)
	service.OwnerReferences = []metav1.OwnerReference{ownerReference}
	if _, err := provider.core.Services(provider.options.Namespace).Create(startupCtx, service, metav1.CreateOptions{}); err != nil {
		cleanup()
		return InstanceHandle{}, fmt.Errorf("create arena service: %w", err)
	}
	if err := provider.waitForRunning(startupCtx, pod.Name); err != nil {
		cleanup()
		return InstanceHandle{}, err
	}
	if err := provider.waitForServiceEndpoint(startupCtx, name); err != nil {
		cleanup()
		return InstanceHandle{}, err
	}

	startedAt := provider.now().UTC()
	lifetime := spec.Lifetime
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	return InstanceHandle{
		ID:          spec.ID,
		ProviderRef: name,
		Status:      "running",
		EntryURL:    InstanceEntryURL(spec.ID, spec.RuntimeTemplate),
		StartedAt:   startedAt,
		ExpiresAt:   startedAt.Add(lifetime),
	}, nil
}

func podOwnerReference(pod *corev1.Pod) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: corev1.SchemeGroupVersion.String(),
		Kind:       "Pod",
		Name:       pod.Name,
		UID:        pod.UID,
	}
}

func (provider *KubernetesProvider) attachPodOwner(ctx context.Context, owner metav1.OwnerReference, secret *corev1.Secret, configMap *corev1.ConfigMap, networkPolicy *networkingv1.NetworkPolicy) error {
	if secret != nil {
		secret.OwnerReferences = []metav1.OwnerReference{owner}
		if _, err := provider.core.Secrets(provider.options.Namespace).Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("attach arena pod owner to secret: %w", err)
		}
	}
	if configMap != nil {
		configMap.OwnerReferences = []metav1.OwnerReference{owner}
		if _, err := provider.core.ConfigMaps(provider.options.Namespace).Update(ctx, configMap, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("attach arena pod owner to config map: %w", err)
		}
	}
	networkPolicy.OwnerReferences = []metav1.OwnerReference{owner}
	if _, err := provider.networking.NetworkPolicies(provider.options.Namespace).Update(ctx, networkPolicy, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("attach arena pod owner to network policy: %w", err)
	}
	return nil
}

func (provider *KubernetesProvider) pod(spec InstanceSpec, name string, labels map[string]string) *corev1.Pod {
	runtimeTemplate := normalizedRuntimeTemplate(spec)
	container := corev1.Container{
		Name:  "challenge",
		Image: provider.image(spec.Image, spec.ImageDigest),
		Ports: []corev1.ContainerPort{{ContainerPort: int32(spec.ExposedPort)}},
		Env:   provider.environment(spec, name),
		Resources: corev1.ResourceRequirements{
			Requests: resourceList(spec),
			Limits:   resourceList(spec),
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: boolPtr(false),
			RunAsNonRoot:             boolPtr(true),
			RunAsUser:                int64Ptr(65532),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
	}
	switch runtimeTemplate {
	case deploymentplan.RuntimeStaticHTML:
		container.VolumeMounts = append(container.VolumeMounts,
			corev1.VolumeMount{Name: "runtime", MountPath: "/usr/share/nginx/html/index.html", SubPath: "index.html", ReadOnly: true},
			corev1.VolumeMount{Name: "tmp", MountPath: "/tmp"},
		)
	case deploymentplan.RuntimeBasicWeb:
		container.Command = []string{"python", "/opt/lure/server.py"}
		container.Env = append(container.Env,
			corev1.EnvVar{Name: "LURE_SCENARIO_PATH", Value: "/opt/lure/scenario.json"},
			corev1.EnvVar{Name: "PYTHONDONTWRITEBYTECODE", Value: "1"},
		)
		container.VolumeMounts = append(container.VolumeMounts,
			corev1.VolumeMount{Name: "runtime", MountPath: "/opt/lure", ReadOnly: true},
		)
	case deploymentplan.RuntimeFileDownload:
		container.Command = []string{"python", "/opt/lure/server.py"}
		container.Env = append(container.Env,
			corev1.EnvVar{Name: "LURE_MANIFEST_PATH", Value: "/opt/lure/manifest.json"},
			corev1.EnvVar{Name: "PYTHONDONTWRITEBYTECODE", Value: "1"},
		)
		container.VolumeMounts = append(container.VolumeMounts,
			corev1.VolumeMount{Name: "runtime", MountPath: "/opt/lure", ReadOnly: true},
		)
	}
	// No HTTP startup/readiness probes: a challenge that returns a non-2xx/3xx
	// status on "/" (or only serves specific paths) is still perfectly usable,
	// but kubelet's HTTP probe would kill it as "unhealthy". The provider only
	// treats an exited container or a Failed pod as a startup failure.
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: provider.options.Namespace, Labels: labels},
		Spec: corev1.PodSpec{
			ActiveDeadlineSeconds: int64Ptr(runtimeActiveDeadlineSeconds(spec.Lifetime)),
			// Pod deletion still stops the exercise, while an accidental nginx or
			// Python exit is recovered in place by kubelet with its normal backoff.
			RestartPolicy:                 corev1.RestartPolicyAlways,
			Containers:                    []corev1.Container{container},
			AutomountServiceAccountToken:  boolPtr(false),
			ServiceAccountName:            provider.options.ServiceAccount,
			TerminationGracePeriodSeconds: int64Ptr(5),
		},
	}
	if runtimeTemplate == deploymentplan.RuntimeStaticHTML || runtimeTemplate == deploymentplan.RuntimeBasicWeb || runtimeTemplate == deploymentplan.RuntimeFileDownload {
		pod.Spec.Volumes = []corev1.Volume{
			{Name: "runtime", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}},
		}
		if runtimeTemplate == deploymentplan.RuntimeStaticHTML {
			pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
		}
	}
	if provider.options.ImagePullSecret != "" {
		pod.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: provider.options.ImagePullSecret}}
	}
	return pod
}

func runtimeActiveDeadlineSeconds(lifetime time.Duration) int64 {
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	return int64((lifetime + runtimeDeadlineBuffer) / time.Second)
}

func (provider *KubernetesProvider) service(spec InstanceSpec, name string, labels map[string]string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: provider.options.Namespace, Labels: labels},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: map[string]string{managedLabel: "true", instanceLabel: spec.ID, deploymentLabel: provider.options.DeploymentID},
			Ports:    []corev1.ServicePort{{Name: "http", Port: int32(spec.ExposedPort), TargetPort: intstr.FromInt(spec.ExposedPort)}},
		},
	}
}

// networkPolicy blocks every outbound connection from a challenge. Inbound
// traffic stays unrestricted inside the cluster so the Kubernetes Service
// proxy cannot be broken by provider-specific source CIDRs. The Service is
// ClusterIP-only and is reached by students exclusively through Lure's
// authenticated backend proxy; the challenge still has no public endpoint.
func (provider *KubernetesProvider) networkPolicy(spec InstanceSpec, name string, labels map[string]string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: provider.options.Namespace, Labels: labels},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
				managedLabel: "true", instanceLabel: spec.ID, deploymentLabel: provider.options.DeploymentID,
			}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress:      []networkingv1.NetworkPolicyEgressRule{},
		},
	}
}

func (provider *KubernetesProvider) environment(spec InstanceSpec, secretName string) []corev1.EnvVar {
	keys := make([]string, 0, len(spec.Environment))
	for key := range spec.Environment {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]corev1.EnvVar, 0, len(keys))
	for _, key := range keys {
		if key == "LURE_FLAG" {
			result = append(result, corev1.EnvVar{Name: key, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secretName}, Key: key}}})
			continue
		}
		result = append(result, corev1.EnvVar{Name: key, Value: spec.Environment[key]})
	}
	return result
}

func (provider *KubernetesProvider) waitForRunning(ctx context.Context, name string) error {
	var latest *corev1.Pod
	err := wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, provider.options.StartupTimeout, true, func(ctx context.Context) (bool, error) {
		pod, err := provider.core.Pods(provider.options.Namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			// Kubernetes API transport failures are recoverable within the
			// bounded startup attempt. Returning them here used to trigger an
			// immediate cleanup, even while the container was still starting.
			return false, nil
		}
		latest = pod
		switch pod.Status.Phase {
		case corev1.PodRunning:
			// A Running pod is considered started. The old PodReady gate
			// depended on kubelet's HTTP readiness probe hitting "/", which
			// misjudged usable challenges (non-2xx on "/" or path-specific
			// routes) as dead and forced a cleanup. Only a genuinely exited
			// container or a Failed pod counts as a startup failure now.
			if podProcessExited(pod) {
				return false, provider.startupFailure(name, pod, false)
			}
			return true, nil
		case corev1.PodFailed, corev1.PodSucceeded:
			return false, provider.startupFailure(name, pod, false)
		default:
			if podProcessExited(pod) {
				return false, provider.startupFailure(name, pod, false)
			}
			return false, nil
		}
	})
	if err != nil {
		var startupErr *podStartupError
		if errors.As(err, &startupErr) {
			return startupErr
		}
		return provider.startupFailure(name, latest, true)
	}
	return nil
}

// waitForServiceEndpoint closes the short race between a Pod reaching Running
// and the endpoints controller publishing it behind the ClusterIP Service.
// Calling the Kubernetes Service proxy during that window returns 503, which
// otherwise leaves the student-facing container page stuck on loading.
func (provider *KubernetesProvider) waitForServiceEndpoint(ctx context.Context, name string) error {
	err := wait.PollUntilContextTimeout(ctx, 500*time.Millisecond, provider.options.StartupTimeout, true, func(ctx context.Context) (bool, error) {
		endpoints, err := provider.core.Endpoints(provider.options.Namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) || err != nil {
			return false, nil
		}
		for _, subset := range endpoints.Subsets {
			if len(subset.Addresses) > 0 {
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("arena service %s has no ready endpoint before startup deadline: %w", name, err)
	}
	return nil
}

type podStartupError struct{ detail string }

func (err *podStartupError) Error() string { return err.detail }

func podProcessExited(pod *corev1.Pod) bool {
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == "challenge" && status.State.Terminated != nil {
			return true
		}
	}
	return false
}

// startupFailure gathers the evidence that is durable enough to justify
// cleanup. Its text is persisted in ArenaInstance.failure_reason by the
// service, so an operator can see the exit code and final container output
// without having to race Kubernetes garbage collection.
func (provider *KubernetesProvider) startupFailure(name string, pod *corev1.Pod, timedOut bool) error {
	details := make([]string, 0, 4)
	if timedOut {
		details = append(details, fmt.Sprintf("startup timed out after %s", provider.options.StartupTimeout))
	}
	if pod == nil {
		details = append(details, "pod status was unavailable")
	} else {
		details = append(details, "pod phase="+string(pod.Status.Phase))
		if reason := strings.TrimSpace(pod.Status.Reason); reason != "" {
			details = append(details, "reason="+reason)
		}
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != "challenge" || status.State.Terminated == nil {
				continue
			}
			terminated := status.State.Terminated
			containerDetail := fmt.Sprintf("challenge exited with code %d", terminated.ExitCode)
			if reason := strings.TrimSpace(terminated.Reason); reason != "" {
				containerDetail += " (" + reason + ")"
			}
			details = append(details, containerDetail)
		}
	}
	if logs := provider.startupLogs(name); logs != "" {
		details = append(details, "container logs: "+logs)
	}
	return &podStartupError{detail: "arena pod " + name + " startup failed: " + strings.Join(details, "; ")}
}

func (provider *KubernetesProvider) startupLogs(name string) string {
	logCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := provider.core.Pods(provider.options.Namespace).GetLogs(name, &corev1.PodLogOptions{
		Container: "challenge",
		TailLines: int64Ptr(startupLogTailLines),
	}).Stream(logCtx)
	if err != nil {
		return ""
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, startupLogLimit))
	if err != nil {
		return ""
	}
	return redactStartupLogs(strings.Join(strings.Fields(string(raw)), " "))
}

func redactStartupLogs(logs string) string {
	for {
		start := strings.Index(logs, "LURE{")
		if start < 0 {
			return logs
		}
		end := strings.Index(logs[start:], "}")
		if end < 0 {
			return logs[:start] + "LURE{REDACTED}"
		}
		end += start + 1
		logs = logs[:start] + "LURE{REDACTED}" + logs[end:]
	}
}

func (provider *KubernetesProvider) Inspect(ctx context.Context, ref string) (InstanceHandle, error) {
	pod, err := provider.core.Pods(provider.options.Namespace).Get(ctx, ref, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return InstanceHandle{}, ErrNotFound
	}
	if err != nil {
		return InstanceHandle{}, err
	}
	return InstanceHandle{ID: pod.Labels[instanceLabel], ProviderRef: ref, Status: strings.ToLower(string(pod.Status.Phase)), EntryURL: InstanceContentURL(pod.Labels[instanceLabel])}, nil
}

func (provider *KubernetesProvider) owns(labels map[string]string) bool {
	return labels[managedLabel] == "true" && labels[deploymentLabel] == provider.options.DeploymentID
}

func (provider *KubernetesProvider) Delete(ctx context.Context, ref string) error {
	// Delete and observe the Pod first. Removing its mounted ConfigMap before
	// the kubelet has stopped the Pod creates misleading MountVolume warnings
	// and can turn a clean shutdown into a readiness failure in Sealos events.
	cleanupCtx, cancel := boundedCleanupContext(ctx)
	defer cancel()
	pod, err := provider.core.Pods(provider.options.Namespace).Get(cleanupCtx, ref, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && provider.owns(pod.Labels) {
		if err := provider.core.Pods(provider.options.Namespace).Delete(cleanupCtx, ref, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if err := provider.waitForPodDeletion(cleanupCtx, ref); err != nil {
			return err
		}
	}
	resources := []func() error{
		func() error {
			if provider.networking == nil {
				return nil
			}
			resource, err := provider.networking.NetworkPolicies(provider.options.Namespace).Get(cleanupCtx, ref, metav1.GetOptions{})
			if err != nil || !provider.owns(resource.Labels) {
				return err
			}
			return provider.networking.NetworkPolicies(provider.options.Namespace).Delete(cleanupCtx, ref, metav1.DeleteOptions{})
		},
		func() error {
			resource, err := provider.core.Services(provider.options.Namespace).Get(cleanupCtx, ref, metav1.GetOptions{})
			if err != nil || !provider.owns(resource.Labels) {
				return err
			}
			return provider.core.Services(provider.options.Namespace).Delete(cleanupCtx, ref, metav1.DeleteOptions{})
		},
		func() error {
			resource, err := provider.core.Secrets(provider.options.Namespace).Get(cleanupCtx, ref, metav1.GetOptions{})
			if err != nil || !provider.owns(resource.Labels) {
				return err
			}
			return provider.core.Secrets(provider.options.Namespace).Delete(cleanupCtx, ref, metav1.DeleteOptions{})
		},
		func() error {
			resource, err := provider.core.ConfigMaps(provider.options.Namespace).Get(cleanupCtx, ref, metav1.GetOptions{})
			if err != nil || !provider.owns(resource.Labels) {
				return err
			}
			return provider.core.ConfigMaps(provider.options.Namespace).Delete(cleanupCtx, ref, metav1.DeleteOptions{})
		},
	}
	var cleanupErrors []error
	for _, remove := range resources {
		if err := remove(); err != nil && !apierrors.IsNotFound(err) {
			cleanupErrors = append(cleanupErrors, err)
		}
	}
	return errors.Join(cleanupErrors...)
}

func boundedCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, 30*time.Second)
}

func (provider *KubernetesProvider) waitForPodDeletion(ctx context.Context, name string) error {
	err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		_, err := provider.core.Pods(provider.options.Namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		return fmt.Errorf("wait for arena pod %s deletion: %w", name, err)
	}
	return nil
}

func (provider *KubernetesProvider) Health(ctx context.Context) error {
	_, err := provider.core.RESTClient().Get().AbsPath("/version").Do(ctx).Raw()
	return err
}

func (provider *KubernetesProvider) FetchContent(ctx context.Context, ref string) ([]byte, error) {
	response, err := provider.ProxyHTTP(ctx, ref, HTTPRequest{Method: http.MethodGet, Path: "/"})
	return response.Body, err
}

func (provider *KubernetesProvider) ProxyHTTP(ctx context.Context, ref string, input HTTPRequest) (HTTPResponse, error) {
	method := strings.ToUpper(strings.TrimSpace(input.Method))
	if !IsSupportedProxyMethod(method) {
		return HTTPResponse{}, fmt.Errorf("%w: unsupported proxy method", ErrNotConfigured)
	}
	rawPath := strings.TrimSpace(input.Path)
	for _, segment := range strings.Split(strings.ReplaceAll(rawPath, "\\", "/"), "/") {
		if segment == ".." {
			return HTTPResponse{}, fmt.Errorf("%w: invalid proxy path", ErrNotConfigured)
		}
	}
	cleanPath := path.Clean("/" + rawPath)
	if len(cleanPath) > 1024 || len(input.RawQuery) > 2048 {
		return HTTPResponse{}, fmt.Errorf("%w: invalid proxy path", ErrNotConfigured)
	}
	values, err := url.ParseQuery(input.RawQuery)
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("invalid proxy query: %w", err)
	}
	// Buffer the request body so client-go can set Content-Length. A streamed
	// reader of unknown length is sent with chunked transfer encoding, which
	// the challenge's Python http.server does not decode: the form body would
	// arrive empty and every login attempt would fail. The handler already
	// caps the body at 64 KiB, so buffering stays bounded.
	var bodyBytes []byte
	if input.Body != nil {
		bodyBytes, err = io.ReadAll(input.Body)
		if err != nil {
			return HTTPResponse{}, fmt.Errorf("read proxy body: %w", err)
		}
	}
	attempts := 1
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		attempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		request := provider.core.RESTClient().Verb(method).
			Namespace(provider.options.Namespace).
			Resource("services").
			Name("http:" + ref + ":http").
			SubResource("proxy")
		if cleanPath != "/" {
			request = request.Suffix(strings.Split(strings.TrimPrefix(cleanPath, "/"), "/")...)
		}
		for key, items := range values {
			for _, value := range items {
				request.Param(key, value)
			}
		}
		if input.ContentType != "" {
			request.SetHeader("Content-Type", input.ContentType)
		}
		if bodyBytes != nil {
			request.Body(bodyBytes)
		}
		statusCode := http.StatusOK
		contentType := ""
		raw, requestErr := request.Do(ctx).StatusCode(&statusCode).ContentType(&contentType).Raw()
		if requestErr == nil {
			return HTTPResponse{StatusCode: statusCode, ContentType: contentType, Body: raw}, nil
		}
		if apierrors.IsNotFound(requestErr) {
			return HTTPResponse{}, ErrNotFound
		}
		// The API server forwards the challenge's own non-2xx responses
		// (for example the 401 wrong-password page) verbatim, but client-go
		// reports them as errors. Pass those HTML payloads through so the
		// student sees the challenge's actual response instead of a 502.
		if statusCode >= 200 && statusCode <= 599 && len(raw) > 0 &&
			strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/html") {
			return HTTPResponse{StatusCode: statusCode, ContentType: contentType, Body: raw}, nil
		}
		lastErr = requestErr
		if attempt+1 < attempts {
			timer := time.NewTimer(300 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return HTTPResponse{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return HTTPResponse{}, fmt.Errorf("proxy arena service: %w", lastErr)
}

func normalizedRuntimeTemplate(spec InstanceSpec) string {
	if spec.RuntimeTemplate == deploymentplan.RuntimeBasicWeb {
		return deploymentplan.RuntimeBasicWeb
	}
	if spec.RuntimeTemplate == deploymentplan.RuntimeFileDownload {
		return deploymentplan.RuntimeFileDownload
	}
	if spec.RuntimeTemplate == deploymentplan.RuntimeStaticHTML {
		return deploymentplan.RuntimeStaticHTML
	}
	if spec.RuntimeTemplate == deploymentplan.RuntimeCustomImage {
		return deploymentplan.RuntimeCustomImage
	}
	return ""
}

func runtimeAssetData(spec InstanceSpec) (map[string]string, error) {
	content := strings.TrimSpace(spec.AssetContent)
	if content == "" {
		content = strings.TrimSpace(spec.StaticHTML)
	}
	switch normalizedRuntimeTemplate(spec) {
	case deploymentplan.RuntimeBasicWeb:
		if content == "" {
			return nil, fmt.Errorf("%w: runtime asset is required", ErrNotConfigured)
		}
		normalized, _, err := challengeruntime.Normalize(content)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid basic web scenario", ErrNotConfigured)
		}
		return map[string]string{"scenario.json": normalized, "server.py": basicWebServerSource}, nil
	case deploymentplan.RuntimeStaticHTML:
		if content == "" {
			return nil, fmt.Errorf("%w: runtime asset is required", ErrNotConfigured)
		}
		return map[string]string{"index.html": content}, nil
	case deploymentplan.RuntimeFileDownload:
		if content == "" {
			return nil, fmt.Errorf("%w: runtime manifest is required", ErrNotConfigured)
		}
		return map[string]string{"manifest.json": content, "server.py": fileDownloadServerSource}, nil
	default:
		return nil, nil
	}
}

func (provider *KubernetesProvider) image(imageRef, digest string) string {
	registry := strings.TrimSuffix(strings.TrimSpace(provider.options.ImageRegistry), "/")
	if registry != "" && strings.HasPrefix(imageRef, "lure/") {
		imageRef = registry + "/" + imageRef
	}
	if digest != "" && !strings.Contains(imageRef, "@") {
		imageRef += "@" + digest
	}
	return imageRef
}

func resourceName(id string) string {
	return "lure-" + strings.ToLower(strings.ReplaceAll(id, "_", "-"))
}

func resourceList(spec InstanceSpec) corev1.ResourceList {
	result := corev1.ResourceList{
		corev1.ResourceCPU:    *resource.NewMilliQuantity(int64(spec.CPUDeciCores)*100, resource.DecimalSI),
		corev1.ResourceMemory: *resource.NewQuantity(int64(spec.MemoryMB)*1024*1024, resource.BinarySI),
	}
	if spec.StorageMB > 0 {
		result[corev1.ResourceEphemeralStorage] = *resource.NewQuantity(int64(spec.StorageMB)*1024*1024, resource.BinarySI)
	}
	return result
}

func boolPtr(value bool) *bool                               { return &value }
func int64Ptr(value int64) *int64                            { return &value }
func intstrPtr(value intstr.IntOrString) *intstr.IntOrString { return &value }

var _ Provider = (*KubernetesProvider)(nil)
var _ HTTPProxyProvider = (*KubernetesProvider)(nil)

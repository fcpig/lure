package arena

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"lure.local/server/internal/deploymentplan"
)

// TestKubernetesLiveConnection is an opt-in, read-only diagnostic for the
// kubeconfig exported by Sealos. Ordinary go test runs skip it.
func TestKubernetesLiveConnection(t *testing.T) {
	path := os.Getenv("LURE_LIVE_KUBECONFIG")
	if path == "" {
		t.Skip("set LURE_LIVE_KUBECONFIG to run the read-only Sealos check")
	}

	loading := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: path},
		&clientcmd.ConfigOverrides{},
	)
	config, err := loading.ClientConfig()
	if err != nil {
		t.Fatalf("load kubeconfig: %v", err)
	}
	namespace, _, err := loading.Namespace()
	if err != nil {
		t.Fatalf("read current namespace: %v", err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatalf("create Kubernetes client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	version, err := client.Discovery().ServerVersion()
	if err != nil {
		t.Fatalf("connect to Kubernetes API: %v", err)
	}
	t.Logf("connected: namespace=%s kubernetes=%s", namespace, version.GitVersion)
	checks := []authorizationv1.ResourceAttributes{
		{Namespace: namespace, Verb: "create", Group: "", Resource: "pods"},
		{Namespace: namespace, Verb: "delete", Group: "", Resource: "pods"},
		{Namespace: namespace, Verb: "create", Group: "", Resource: "services"},
		{Namespace: namespace, Verb: "delete", Group: "", Resource: "services"},
		{Namespace: namespace, Verb: "get", Group: "", Resource: "services", Subresource: "proxy"},
		{Namespace: namespace, Verb: "create", Group: "", Resource: "configmaps"},
		{Namespace: namespace, Verb: "update", Group: "", Resource: "configmaps"},
		{Namespace: namespace, Verb: "delete", Group: "", Resource: "configmaps"},
		{Namespace: namespace, Verb: "create", Group: "", Resource: "secrets"},
		{Namespace: namespace, Verb: "update", Group: "", Resource: "secrets"},
		{Namespace: namespace, Verb: "delete", Group: "", Resource: "secrets"},
		{Namespace: namespace, Verb: "update", Group: "networking.k8s.io", Resource: "networkpolicies"},
	}
	for _, attributes := range checks {
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
			Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &attributes},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("check %s %s/%s: %v", attributes.Verb, attributes.Resource, attributes.Subresource, err)
		}
		if !review.Status.Allowed {
			t.Errorf("missing permission: %s %s/%s (%s)", attributes.Verb, attributes.Resource, attributes.Subresource, review.Status.Reason)
		}
	}
	selector := managedLabel + "=true"
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		t.Fatalf("list managed pods: %v", err)
	}
	services, err := client.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		t.Fatalf("list managed services: %v", err)
	}
	configMaps, err := client.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		t.Fatalf("list managed configmaps: %v", err)
	}
	secrets, err := client.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		t.Fatalf("list managed secrets: %v", err)
	}
	podNames := make(map[string]struct{}, len(pods.Items))
	for _, pod := range pods.Items {
		podNames[pod.Name] = struct{}{}
	}
	ancillaryNames := map[string][]string{"service": {}, "configmap": {}, "secret": {}}
	for _, service := range services.Items {
		ancillaryNames["service"] = append(ancillaryNames["service"], service.Name)
	}
	for _, configMap := range configMaps.Items {
		ancillaryNames["configmap"] = append(ancillaryNames["configmap"], configMap.Name)
	}
	for _, secret := range secrets.Items {
		ancillaryNames["secret"] = append(ancillaryNames["secret"], secret.Name)
	}
	for kind, names := range ancillaryNames {
		for _, name := range names {
			if _, found := podNames[name]; !found {
				t.Errorf("orphaned managed %s without Pod: %s", kind, name)
			}
		}
	}
	t.Logf("managed resources: pods=%d services=%d configmaps=%d secrets=%d", len(pods.Items), len(services.Items), len(configMaps.Items), len(secrets.Items))
}

// TestKubernetesLiveDeploymentSmoke is an opt-in write test for the complete
// provider lifecycle. It creates the same four Kubernetes resources as a
// static HTML question, verifies that the Service proxy returns the page, and
// removes every resource before returning. Keep it explicitly gated because a
// real cluster is involved and the image may need to be pulled on first use.
func TestKubernetesLiveDeploymentSmoke(t *testing.T) {
	if os.Getenv("LURE_LIVE_DEPLOYMENT_SMOKE") != "1" {
		t.Skip("set LURE_LIVE_DEPLOYMENT_SMOKE=1 to create and remove a real Sealos test instance")
	}
	encoded := strings.TrimSpace(os.Getenv("ARENA_KUBECONFIG_B64"))
	if encoded == "" {
		t.Fatal("ARENA_KUBECONFIG_B64 is required for the deployment smoke test")
	}
	kubeconfigData, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode ARENA_KUBECONFIG_B64: %v", err)
	}
	rawConfig, err := clientcmd.Load(kubeconfigData)
	if err != nil {
		t.Fatalf("parse kubeconfig: %v", err)
	}
	namespace := strings.TrimSpace(os.Getenv("ARENA_NAMESPACE"))
	if namespace == "" {
		contextConfig := rawConfig.Contexts[rawConfig.CurrentContext]
		if contextConfig != nil {
			namespace = contextConfig.Namespace
		}
	}
	if namespace == "" {
		t.Fatal("ARENA_NAMESPACE is required when the kubeconfig context has no namespace")
	}
	provider, err := NewKubernetesProvider(KubernetesOptions{
		KubeconfigData: kubeconfigData,
		Namespace:      namespace,
		DeploymentID:   "live-test",
		StartupTimeout: 90 * time.Second,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	instanceID := "live-smoke-" + time.Now().UTC().Format("20060102150405")
	handle, err := provider.Create(ctx, InstanceSpec{
		ID: instanceID, Image: "nginxinc/nginx-unprivileged:stable-alpine", ExposedPort: 8080,
		CPUDeciCores: 1, MemoryMB: 128, StorageMB: 32, Lifetime: time.Minute,
		RuntimeTemplate: deploymentplan.RuntimeStaticHTML,
		Environment:     map[string]string{"LURE_FLAG": "LURE{live_smoke}"},
		StaticHTML:      "<!doctype html><title>Lure live smoke</title><p>live-smoke-ok</p>",
	})
	if err != nil {
		t.Fatalf("create live instance: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if cleanupErr := provider.Delete(cleanupCtx, handle.ProviderRef); cleanupErr != nil {
			t.Errorf("cleanup live instance %q: %v", handle.ProviderRef, cleanupErr)
		}
	}()
	content, err := provider.FetchContent(ctx, handle.ProviderRef)
	if err != nil {
		t.Fatalf("fetch live instance content: %v", err)
	}
	if !strings.Contains(string(content), "live-smoke-ok") {
		t.Fatalf("live instance returned unexpected content: %q", string(content))
	}
	for kind, load := range map[string]func() error{
		"pod": func() error {
			_, getErr := provider.core.Pods(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"service": func() error {
			_, getErr := provider.core.Services(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"configmap": func() error {
			_, getErr := provider.core.ConfigMaps(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"secret": func() error {
			_, getErr := provider.core.Secrets(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
	} {
		if err := load(); err != nil {
			t.Fatalf("managed %s was not created: %v", kind, err)
		}
	}
	if err := provider.Delete(ctx, handle.ProviderRef); err != nil {
		t.Fatalf("delete live instance: %v", err)
	}
	for kind, load := range map[string]func() error{
		"pod": func() error {
			_, getErr := provider.core.Pods(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"service": func() error {
			_, getErr := provider.core.Services(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"configmap": func() error {
			_, getErr := provider.core.ConfigMaps(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
		"secret": func() error {
			_, getErr := provider.core.Secrets(namespace).Get(ctx, handle.ProviderRef, metav1.GetOptions{})
			return getErr
		},
	} {
		if err := load(); !apierrors.IsNotFound(err) {
			t.Fatalf("managed %s remained after cleanup: %v", kind, err)
		}
	}
	t.Logf("created and served test instance %s", handle.ProviderRef)
}

// TestKubernetesLivePreview keeps one real, Lure-managed challenge container
// running briefly so an operator can inspect it in the Sealos console. It is
// deliberately opt-in, capped at ten minutes, and always deletes the complete
// resource set when the preview ends.
func TestKubernetesLivePreview(t *testing.T) {
	if os.Getenv("LURE_LIVE_PREVIEW") != "1" {
		t.Skip("set LURE_LIVE_PREVIEW=1 to keep one real Sealos preview instance briefly")
	}
	path := os.Getenv("LURE_LIVE_KUBECONFIG")
	if path == "" {
		t.Fatal("LURE_LIVE_KUBECONFIG is required for the preview")
	}
	kubeconfigData, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read kubeconfig: %v", err)
	}
	duration := 5 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("LURE_LIVE_PREVIEW_DURATION")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed < time.Minute || parsed > 10*time.Minute {
			t.Fatal("LURE_LIVE_PREVIEW_DURATION must be between 1m and 10m")
		}
		duration = parsed
	}
	loading := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: path},
		&clientcmd.ConfigOverrides{},
	)
	namespace, _, err := loading.Namespace()
	if err != nil {
		t.Fatalf("read current namespace: %v", err)
	}
	provider, err := NewKubernetesProvider(KubernetesOptions{
		KubeconfigData: kubeconfigData, Namespace: namespace, DeploymentID: "live-test", StartupTimeout: 90 * time.Second,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	handle, err := provider.Create(ctx, InstanceSpec{
		ID:    "live-preview-" + time.Now().UTC().Format("20060102150405"),
		Image: "nginxinc/nginx-unprivileged:stable-alpine", ExposedPort: 8080,
		CPUDeciCores: 1, MemoryMB: 128, StorageMB: 32, Lifetime: duration,
		Environment: map[string]string{"LURE_FLAG": "LURE{preview_only}"},
		StaticHTML:  "<!doctype html><title>Lure Sealos preview</title><h1>Lure Sealos 题目容器正在运行</h1><p>这是自动清理的预览实例。</p>",
	})
	if err != nil {
		t.Fatalf("create preview instance: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if cleanupErr := provider.Delete(cleanupCtx, handle.ProviderRef); cleanupErr != nil {
			t.Errorf("clean up preview %q: %v", handle.ProviderRef, cleanupErr)
		}
	}()
	t.Logf("PREVIEW_READY namespace=%s pod=%s duration=%s", namespace, handle.ProviderRef, duration)
	timer := time.NewTimer(duration)
	defer timer.Stop()
	<-timer.C
}

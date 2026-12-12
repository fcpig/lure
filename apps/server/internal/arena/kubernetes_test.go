package arena

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"lure.local/server/internal/deploymentplan"
)

const testDeploymentID = "test-deployment"

func markCreatedServicesReady(client *fake.Clientset) {
	client.PrependReactor("create", "services", func(action ktesting.Action) (bool, runtime.Object, error) {
		service := action.(ktesting.CreateAction).GetObject().(*corev1.Service)
		err := client.Tracker().Add(&corev1.Endpoints{
			ObjectMeta: metav1.ObjectMeta{Name: service.Name, Namespace: service.Namespace},
			Subsets:    []corev1.EndpointSubset{{Addresses: []corev1.EndpointAddress{{IP: "10.0.0.2"}}}},
		})
		return false, nil, err
	})
}

func TestKubernetesProviderRejectsInvalidDeploymentID(t *testing.T) {
	for _, deploymentID := range []string{"", "bad/value"} {
		if _, err := NewKubernetesProvider(KubernetesOptions{DeploymentID: deploymentID}); err == nil {
			t.Fatalf("NewKubernetesProvider accepted deployment ID %q", deploymentID)
		}
	}
}

func TestKubernetesProviderCreatesMountedAssetsAndDeletesPodFirst(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
		pod := action.(ktesting.CreateAction).GetObject().(*corev1.Pod)
		pod.UID = "pod-uid-asset-test"
		pod.Status.Phase = corev1.PodRunning
		pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
		return false, nil, nil
	})
	markCreatedServicesReady(client)
	provider := newKubernetesProvider(client.CoreV1(), KubernetesOptions{Namespace: "arena", DeploymentID: testDeploymentID, StartupTimeout: time.Second}, client.NetworkingV1())
	handle, err := provider.Create(context.Background(), InstanceSpec{
		ID: "asset-test", Image: "nginxinc/nginx-unprivileged:stable-alpine", ExposedPort: 8080,
		CPUDeciCores: 1, MemoryMB: 128, StorageMB: 32, Lifetime: time.Minute,
		RuntimeTemplate: deploymentplan.RuntimeStaticHTML,
		Labels:          map[string]string{deploymentLabel: "attempted-override"},
		Environment:     map[string]string{"LURE_FLAG": "LURE{test}"}, StaticHTML: "<p>local test</p>",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{}); err != nil {
		t.Fatalf("ConfigMap was not created before the Pod: %v", err)
	}
	pod, err := client.CoreV1().Pods("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pod: %v", err)
	}
	if len(pod.Spec.Volumes) != 2 || pod.Spec.Volumes[0].ConfigMap == nil {
		t.Fatalf("static HTML ConfigMap is not mounted: %#v", pod.Spec.Volumes)
	}
	if pod.Labels[deploymentLabel] != testDeploymentID {
		t.Fatalf("Pod deployment label = %q", pod.Labels[deploymentLabel])
	}
	if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != int64((6*time.Minute)/time.Second) {
		t.Fatalf("pod active deadline = %v, want 6 minutes", pod.Spec.ActiveDeadlineSeconds)
	}
	service, err := client.CoreV1().Services("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get service: %v", err)
	}
	if service.Labels[deploymentLabel] != testDeploymentID || service.Spec.Selector[deploymentLabel] != testDeploymentID {
		t.Fatalf("Service deployment isolation labels = %#v selector = %#v", service.Labels, service.Spec.Selector)
	}
	if len(service.OwnerReferences) != 1 || service.OwnerReferences[0].UID != pod.UID || service.OwnerReferences[0].Kind != "Pod" {
		t.Fatalf("Service owner reference = %#v", service.OwnerReferences)
	}
	configMap, err := client.CoreV1().ConfigMaps("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil || len(configMap.OwnerReferences) != 1 || configMap.OwnerReferences[0].UID != pod.UID {
		t.Fatalf("ConfigMap owner reference = %#v err=%v", configMap.OwnerReferences, err)
	}
	secret, err := client.CoreV1().Secrets("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil || len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].UID != pod.UID {
		t.Fatalf("Secret owner reference = %#v err=%v", secret.OwnerReferences, err)
	}
	policy, err := client.NetworkingV1().NetworkPolicies("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil || len(policy.Spec.Ingress) != 0 || len(policy.Spec.Egress) != 0 || len(policy.Spec.PolicyTypes) != 1 || policy.Spec.PolicyTypes[0] != networkingv1.PolicyTypeEgress {
		t.Fatalf("network isolation policy is incorrect: %#v err=%v", policy, err)
	}
	if len(policy.OwnerReferences) != 1 || policy.OwnerReferences[0].UID != pod.UID {
		t.Fatalf("NetworkPolicy owner reference = %#v", policy.OwnerReferences)
	}
	if err := provider.Delete(context.Background(), handle.ProviderRef); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for _, get := range []func() error{
		func() error {
			_, err := client.CoreV1().Pods("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
			return err
		},
		func() error {
			_, err := client.CoreV1().ConfigMaps("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
			return err
		},
		func() error {
			_, err := client.CoreV1().Secrets("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
			return err
		},
		func() error {
			_, err := client.CoreV1().Services("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
			return err
		},
		func() error {
			_, err := client.NetworkingV1().NetworkPolicies("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
			return err
		},
	} {
		if err := get(); !apierrors.IsNotFound(err) {
			t.Fatalf("resource remains after delete: %v", err)
		}
	}
}

func TestKubernetesProviderCreatesAuditedBasicWebRuntime(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "pods", func(action ktesting.Action) (bool, runtime.Object, error) {
		pod := action.(ktesting.CreateAction).GetObject().(*corev1.Pod)
		pod.UID = "pod-uid-basic-web-test"
		pod.Status.Phase = corev1.PodRunning
		pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
		return false, nil, nil
	})
	markCreatedServicesReady(client)
	provider := newKubernetesProvider(client.CoreV1(), KubernetesOptions{Namespace: "arena", DeploymentID: testDeploymentID, StartupTimeout: time.Second}, client.NetworkingV1())
	handle, err := provider.Create(context.Background(), InstanceSpec{
		ID: "basic-web-test", Image: "python:3.13-slim", ExposedPort: 8080,
		CPUDeciCores: 1, MemoryMB: 128, StorageMB: 32, Lifetime: time.Minute,
		RuntimeTemplate: deploymentplan.RuntimeBasicWeb, AssetFileName: "scenario.json",
		AssetContent: `{"schemaVersion":"1.0","template":"idor","title":"越权入门","background":"隔离的入门练习。","task":"查看受保护记录。","hint":"观察编号。","visibleLabel":"我的记录","hiddenLabel":"隐藏记录"}`,
		Environment:  map[string]string{"LURE_FLAG": "flag{test}"},
	})
	if err != nil {
		t.Fatalf("create basic runtime: %v", err)
	}
	if handle.EntryURL != "/api/v1/arena/instances/basic-web-test/proxy/" {
		t.Fatalf("basic runtime should open its interactive proxy URL, got %q", handle.EntryURL)
	}
	configMap, err := client.CoreV1().ConfigMaps("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil || configMap.Data["server.py"] == "" || configMap.Data["scenario.json"] == "" {
		t.Fatalf("fixed server and scenario were not mounted: configMap=%#v err=%v", configMap, err)
	}
	pod, err := client.CoreV1().Pods("arena").Get(context.Background(), handle.ProviderRef, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	container := pod.Spec.Containers[0]
	if container.Image != "python:3.13-slim" || len(container.Command) != 2 || container.Command[1] != "/opt/lure/server.py" {
		t.Fatalf("unexpected fixed runtime container: %#v", container)
	}
	if container.SecurityContext == nil || container.SecurityContext.RunAsNonRoot == nil || !*container.SecurityContext.RunAsNonRoot || container.SecurityContext.AllowPrivilegeEscalation == nil || *container.SecurityContext.AllowPrivilegeEscalation || pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Fatalf("basic runtime lost its pod security boundary: %#v", pod.Spec)
	}
	if pod.Spec.RestartPolicy != corev1.RestartPolicyAlways {
		t.Fatalf("restart policy = %s, want Always", pod.Spec.RestartPolicy)
	}
}

func TestKubernetesProviderCannotDeleteAnotherDeployment(t *testing.T) {
	foreignLabels := map[string]string{managedLabel: "true", instanceLabel: "foreign-instance", deploymentLabel: "other-deployment"}
	client := fake.NewSimpleClientset(
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "lure-foreign", Namespace: "arena", Labels: foreignLabels}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "lure-foreign", Namespace: "arena", Labels: foreignLabels}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "lure-foreign", Namespace: "arena", Labels: foreignLabels}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "lure-foreign", Namespace: "arena", Labels: foreignLabels}},
	)
	provider := newKubernetesProvider(client.CoreV1(), KubernetesOptions{Namespace: "arena", DeploymentID: testDeploymentID, StartupTimeout: time.Second}, client.NetworkingV1())

	if err := provider.Delete(context.Background(), "lure-foreign"); err != nil {
		t.Fatalf("foreign deployment delete should be a no-op: %v", err)
	}
	for kind, get := range map[string]func() error{
		"pod": func() error {
			_, err := client.CoreV1().Pods("arena").Get(context.Background(), "lure-foreign", metav1.GetOptions{})
			return err
		},
		"service": func() error {
			_, err := client.CoreV1().Services("arena").Get(context.Background(), "lure-foreign", metav1.GetOptions{})
			return err
		},
		"configmap": func() error {
			_, err := client.CoreV1().ConfigMaps("arena").Get(context.Background(), "lure-foreign", metav1.GetOptions{})
			return err
		},
		"secret": func() error {
			_, err := client.CoreV1().Secrets("arena").Get(context.Background(), "lure-foreign", metav1.GetOptions{})
			return err
		},
	} {
		if err := get(); err != nil {
			t.Fatalf("foreign %s was deleted: %v", kind, err)
		}
	}
}

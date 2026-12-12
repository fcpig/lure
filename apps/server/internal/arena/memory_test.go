package arena

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/deploymentplan"
)

func TestMemoryProviderLifecycle(t *testing.T) {
	provider := NewMemoryProvider(time.Hour)
	fixedNow := time.Date(2026, time.July, 13, 8, 0, 0, 0, time.UTC)
	provider.now = func() time.Time { return fixedNow }

	handle, err := provider.Create(context.Background(), InstanceSpec{ID: "instance-1"})
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if handle.Status != "running" {
		t.Fatalf("status = %q, want running", handle.Status)
	}
	if got, want := handle.ExpiresAt, fixedNow.Add(time.Hour); !got.Equal(want) {
		t.Fatalf("expires at = %s, want %s", got, want)
	}

	// Callers only ever hold the ProviderRef, so that is what Inspect and
	// Delete must accept.
	inspected, err := provider.Inspect(context.Background(), handle.ProviderRef)
	if err != nil {
		t.Fatalf("inspect instance: %v", err)
	}
	if inspected.ProviderRef != "memory:instance-1" {
		t.Fatalf("provider ref = %q", inspected.ProviderRef)
	}

	if err := provider.Delete(context.Background(), handle.ProviderRef); err != nil {
		t.Fatalf("delete instance: %v", err)
	}
	if _, err := provider.Inspect(context.Background(), handle.ProviderRef); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inspect deleted error = %v, want ErrNotFound", err)
	}
}

func TestMemoryProviderSimulatesBasicWebFlagCondition(t *testing.T) {
	provider := NewMemoryProvider(time.Hour)
	handle, err := provider.Create(context.Background(), InstanceSpec{
		ID: "basic-memory", RuntimeTemplate: deploymentplan.RuntimeBasicWeb,
		AssetContent: `{"schemaVersion":"1.0","template":"idor","title":"越权入门","background":"普通用户只应查看自己的资料。","task":"找到受保护的记录。","hint":"观察编号。","visibleLabel":"我的记录","hiddenLabel":"内部记录"}`,
		Environment:  map[string]string{"LURE_FLAG": "flag{memory_dynamic}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := provider.ProxyHTTP(context.Background(), handle.ProviderRef, HTTPRequest{Method: "GET", Path: "/"})
	if err != nil || strings.Contains(string(entry.Body), "flag{memory_dynamic}") {
		t.Fatalf("entry leaked flag: response=%#v err=%v", entry, err)
	}
	solved, err := provider.ProxyHTTP(context.Background(), handle.ProviderRef, HTTPRequest{Method: "GET", Path: "/profile", RawQuery: "id=1002"})
	if err != nil || !strings.Contains(string(solved.Body), "flag{memory_dynamic}") {
		t.Fatalf("exercise did not reveal injected flag: response=%#v err=%v", solved, err)
	}
}

// TestMemoryProviderDeleteUsesProviderRef pins the Provider contract: every
// caller passes the ProviderRef returned by Create, so deleting by that value
// must actually drop the instance instead of reporting ErrNotFound.
func TestMemoryProviderDeleteUsesProviderRef(t *testing.T) {
	provider := NewMemoryProvider(time.Hour)
	handle, err := provider.Create(context.Background(), InstanceSpec{ID: "instance-ref"})
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}
	if err := provider.Delete(context.Background(), handle.ProviderRef); err != nil {
		t.Fatalf("delete by provider ref: %v", err)
	}
	if _, err := provider.Inspect(context.Background(), handle.ProviderRef); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inspect after delete = %v, want ErrNotFound", err)
	}
}

func TestMemoryProviderRejectsDuplicateID(t *testing.T) {
	provider := NewMemoryProvider(time.Hour)
	spec := InstanceSpec{ID: "duplicate"}
	if _, err := provider.Create(context.Background(), spec); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := provider.Create(context.Background(), spec); err == nil {
		t.Fatal("second create succeeded, want duplicate error")
	}
}

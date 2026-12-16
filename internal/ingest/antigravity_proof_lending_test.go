package ingest

import (
	"testing"
	"time"
)

func TestAntigravityProofLendingSnapshot(t *testing.T) {
	const path = "/synthetic/coord"
	c := NewFailureCache(map[string]FailedGeneration{
		path: {Generation: "earlier", Retry: true},
	})
	if (*FailureCache)(nil).CanLendAntigravity(path) || c.CanLendAntigravity(path) || !c.CanLendAntigravity(path+".other") {
		t.Fatal("unavailable cache or retained failure did not restrict lending to healthy paths")
	}
	c.Clear(path)
	c.mu.Lock()
	done := make(chan bool, 1)
	go func() { done <- c.CanLendAntigravity(path) }()
	select {
	case ok := <-done:
		c.mu.Unlock()
		if ok {
			t.Fatal("busy cache allowed a loan")
		}
	case <-time.After(5 * time.Second):
		c.mu.Unlock()
		t.Fatalf("lender waited on cache, eventually returned %v", <-done)
	}
	if !c.CanLendAntigravity(path) {
		t.Fatal("healthy path did not recover")
	}
}

package queue

import "testing"

func TestRegistryGetCopies(t *testing.T) {
	r := NewRegistry()
	r.Add(Job{ID: "a", Token: "t", Status: StatusQueued})
	j, ok := r.Get("a")
	if !ok {
		t.Fatal("job a missing")
	}
	j.Status = StatusDone
	if again, _ := r.Get("a"); again.Status != StatusQueued {
		t.Errorf("registry changed through a copy: %s", again.Status)
	}
}

func TestRegistryStartOnlyQueuedJobs(t *testing.T) {
	r := NewRegistry()
	r.Add(Job{ID: "a", Token: "t", Status: StatusQueued})
	if _, ok := r.Start("a", func() {}); !ok {
		t.Fatal("first start failed")
	}
	if _, ok := r.Start("a", func() {}); ok {
		t.Error("a running job was started again")
	}
}

func TestRegistryListKeepsOrder(t *testing.T) {
	r := NewRegistry()
	for _, id := range []string{"c", "a", "b"} {
		r.Add(Job{ID: id, Token: "t"})
	}
	r.Add(Job{ID: "x", Token: "other"})
	var got string
	for _, j := range r.List("t") {
		got += j.ID
	}
	if got != "cab" {
		t.Errorf("order = %q, want cab", got)
	}
}

func TestRegistryCountsEmpty(t *testing.T) {
	if s := NewRegistry().Counts(); s != (Stats{}) {
		t.Errorf("counts = %+v", s)
	}
}

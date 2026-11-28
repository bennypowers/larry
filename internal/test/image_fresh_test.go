package test

import (
	"fmt"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// imageFresh — 24 h freshness gate (plan 38)
// ---------------------------------------------------------------------------

func TestImageFresh_AbsentImage(t *testing.T) {
	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = fmt.Errorf("no such image")

	fresh, age, err := imageFresh("larry-test", stub, time.Unix(1_000_000_000, 0))
	if err != nil {
		t.Fatalf("imageFresh returned error for absent image: %v", err)
	}
	if fresh {
		t.Error("absent image reported fresh")
	}
	if age != 0 {
		t.Errorf("absent image age = %v, want 0", age)
	}
}

func TestImageFresh_FreshImage(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	stub := newRecRunner()
	stub.setImageAge("larry-test", time.Hour, now)

	fresh, age, err := imageFresh("larry-test", stub, now)
	if err != nil {
		t.Fatalf("imageFresh: %v", err)
	}
	if !fresh {
		t.Error("1 h old image reported stale")
	}
	if age != time.Hour {
		t.Errorf("age = %v, want 1h", age)
	}
}

func TestImageFresh_Boundary(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

	t.Run("just under 24h is fresh", func(t *testing.T) {
		stub := newRecRunner()
		stub.setImageAge("larry-test", ImageMaxAge-time.Minute, now)
		fresh, _, err := imageFresh("larry-test", stub, now)
		if err != nil {
			t.Fatal(err)
		}
		if !fresh {
			t.Error("23h59m old image must be fresh")
		}
	})

	t.Run("just over 24h is stale", func(t *testing.T) {
		stub := newRecRunner()
		stub.setImageAge("larry-test", ImageMaxAge+time.Minute, now)
		fresh, _, err := imageFresh("larry-test", stub, now)
		if err != nil {
			t.Fatal(err)
		}
		if fresh {
			t.Error("24h01m old image must be stale")
		}
	})

	t.Run("exactly 24h is stale", func(t *testing.T) {
		stub := newRecRunner()
		stub.setImageAge("larry-test", ImageMaxAge, now)
		fresh, _, err := imageFresh("larry-test", stub, now)
		if err != nil {
			t.Fatal(err)
		}
		if fresh {
			t.Error("image exactly at the limit must be stale (strict <)")
		}
	})
}

func TestImageFresh_InspectErrorIsNotFresh(t *testing.T) {
	stub := newRecRunner()
	// Image exists but inspect fails.
	stub.fail["podman image inspect --format json larry-test"] = fmt.Errorf("boom")

	fresh, age, err := imageFresh("larry-test", stub, time.Now())
	if err != nil {
		t.Fatalf("inspect error must not propagate as error: %v", err)
	}
	if fresh {
		t.Error("image with failing inspect reported fresh")
	}
	if age != 0 {
		t.Errorf("age = %v, want 0", age)
	}
}

func TestImageFresh_MalformedTimestamp(t *testing.T) {
	stub := newRecRunner()
	stub.out["podman image inspect --format json larry-test"] = `[{"Created":"not-a-timestamp"}]`

	fresh, _, err := imageFresh("larry-test", stub, time.Now())
	if err != nil {
		t.Fatalf("malformed timestamp must not propagate as error: %v", err)
	}
	if fresh {
		t.Error("image with unparseable Created reported fresh")
	}
}

func TestImageMaxAge_Is24h(t *testing.T) {
	if ImageMaxAge != 24*time.Hour {
		t.Errorf("ImageMaxAge = %v, want 24h (Gentoo netiquette: sync at most once a day)", ImageMaxAge)
	}
}

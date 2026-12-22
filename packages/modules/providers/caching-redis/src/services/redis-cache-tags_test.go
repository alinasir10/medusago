package services_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/hitkey-io/medusago/packages/core/utils/src/dal"
	"github.com/hitkey-io/medusago/packages/modules/caching/src/types"
	"github.com/hitkey-io/medusago/packages/modules/providers/caching-redis/src/services"
)

// Ports of the upstream integration test tag-versions.spec.ts (identity
// hasher, so the tag version keys are readable).

const tagTestTag = "Product:list:*"

func tagProvider(t *testing.T, prefix string) (*services.RedisCachingProvider, *redis.Client) {
	t.Helper()
	url := os.Getenv("MEDUSA_TEST_REDIS_URL")
	if url == "" {
		t.Skip("MEDUSA_TEST_REDIS_URL not set")
	}
	opt, _ := redis.ParseURL(url)
	rc := redis.NewClient(opt)
	p := services.NewRedisCachingProvider(rc, prefix, func(s string) string { return s }, nil, services.Options{})
	_ = p.Flush(context.Background())
	t.Cleanup(func() { _ = p.Flush(context.Background()); _ = rc.Close() })
	return p, rc
}

func ttl(n int) *int { return &n }

func set(t *testing.T, p *services.RedisCachingProvider, key string, seconds *int, extra ...func(*types.ProviderSetOptions)) {
	t.Helper()
	data := dal.NewRecord()
	data.Set("key", key)
	o := types.ProviderSetOptions{Key: key, Data: data, TTL: seconds, Tags: []string{tagTestTag}}
	for _, f := range extra {
		f(&o)
	}
	if err := p.Set(context.Background(), o); err != nil {
		t.Fatal(err)
	}
}

func tags(names ...string) func(*types.ProviderSetOptions) {
	return func(o *types.ProviderSetOptions) { o.Tags = names }
}

func optOut(o *types.ProviderSetOptions) {
	f := false
	o.HasOptions, o.AutoInvalidate = true, &f
}

func clearTags(t *testing.T, p *services.RedisCachingProvider, strategy bool, names ...string) {
	t.Helper()
	o := types.ProviderClearOptions{Tags: names}
	if strategy {
		tr := true
		o.Options, o.AutoInvalidate = true, &tr
	}
	if err := p.Clear(context.Background(), o); err != nil {
		t.Fatal(err)
	}
}

// cached reports whether the key is served, checking its data.
func cached(t *testing.T, p *services.RedisCachingProvider, key string) bool {
	t.Helper()
	v, err := p.Get(context.Background(), key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return false
	}
	if got, _ := v.(*dal.Record).Get("key"); got != key {
		t.Fatalf("%s returned %v", key, got)
	}
	return true
}

func expect(t *testing.T, p *services.RedisCachingProvider, want map[string]bool) {
	t.Helper()
	for key, served := range want {
		if got := cached(t, p, key); got != served {
			t.Fatalf("%s served: %v, want %v", key, got, served)
		}
	}
}

func TestTagVersionsGetAndSet(t *testing.T) {
	prefix := "mc-test-get:"
	p, rc := tagProvider(t, prefix)
	ctx := context.Background()
	set(t, p, "untagged", ttl(100), tags())
	set(t, p, "forever", ttl(0))
	set(t, p, "short", ttl(1))
	expect(t, p, map[string]bool{"untagged": true, "forever": true, "short": true, "missing": false})
	if d := rc.TTL(ctx, prefix+"forever").Val(); d != -1 {
		t.Fatalf("ttl %v", d)
	}
	time.Sleep(1200 * time.Millisecond)
	expect(t, p, map[string]bool{"short": false})
	// a rewrite without TTL drops the previous expiry
	set(t, p, "untagged", ttl(0), tags())
	if d := rc.TTL(ctx, prefix+"untagged").Val(); d != -1 {
		t.Fatalf("ttl %v", d)
	}
	// entries of the previous tag index format are misses
	rc.HSet(ctx, prefix+"old", "data", "\x00{\"key\":\"old\"}", "options", "{}")
	expect(t, p, map[string]bool{"old": false})
}

func TestTagVersionsClear(t *testing.T) {
	prefix := "mc-test-clear:"
	p, rc := tagProvider(t, prefix)
	ctx := context.Background()

	set(t, p, "a", ttl(100), tags("Product:1", "Product:list:*"))
	set(t, p, "b", ttl(100), tags("Product:2", "Product:list:*"))
	set(t, p, "c", ttl(100), tags("Customer:1"))
	clearTags(t, p, false, "Product:1")
	expect(t, p, map[string]bool{"a": false, "b": true, "c": true})
	set(t, p, "a", ttl(100), tags("Product:1", "Product:list:*"))
	expect(t, p, map[string]bool{"a": true})
	clearTags(t, p, false, "Product:list:*")
	expect(t, p, map[string]bool{"a": false, "b": false, "c": true})
	if rc.Exists(ctx, prefix+"a").Val() != 0 {
		t.Fatal("outdated entry kept")
	}

	// a strategy clear keeps the entries that opted out
	set(t, p, "auto", ttl(100))
	set(t, p, "manual", ttl(100), optOut)
	clearTags(t, p, true, tagTestTag)
	expect(t, p, map[string]bool{"auto": false, "manual": true})
	clearTags(t, p, false, tagTestTag)
	expect(t, p, map[string]bool{"manual": false})
	// options that don't auto-invalidate
	set(t, p, "auto", ttl(100))
	f := false
	if err := p.Clear(ctx, types.ProviderClearOptions{Tags: []string{tagTestTag}, Options: true, AutoInvalidate: &f}); err != nil {
		t.Fatal(err)
	}
	expect(t, p, map[string]bool{"auto": true})

	// a rewrite keeps neither the tags nor the options of the previous write
	set(t, p, "r", ttl(100), tags("Region:1"))
	set(t, p, "r", ttl(100), tags("Region:2"))
	clearTags(t, p, false, "Region:1")
	expect(t, p, map[string]bool{"r": true})
	set(t, p, "o", ttl(100), tags("Region:3"), optOut)
	set(t, p, "o", ttl(100), tags("Region:3"))
	clearTags(t, p, true, "Region:3")
	expect(t, p, map[string]bool{"o": false})

	// the version key expired before the clear
	set(t, p, "x", ttl(100), tags("Store:1"))
	rc.Del(ctx, prefix+"tv:Store:1")
	rc.HSet(ctx, prefix+"x", "until", "0")
	clearTags(t, p, false, "Store:1")
	expect(t, p, map[string]bool{"x": false})

	// clearing a tag never written creates nothing
	clearTags(t, p, false, "Nothing:1")
	if rc.Exists(ctx, prefix+"tv:Nothing:1", prefix+"tvm:Nothing:1").Val() != 0 {
		t.Fatal("version key created")
	}
	clearTags(t, p, false, "*")
	if n := len(rc.Keys(ctx, prefix+"*").Val()); n != 0 {
		t.Fatalf("%d keys left", n)
	}
}

func TestTagVersionsGenerations(t *testing.T) {
	prefix := "mc-test-gens:"
	p, rc := tagProvider(t, prefix)
	ctx := context.Background()
	gen := func(key string) string { return rc.HGet(ctx, prefix+key, "gen").Val() }

	set(t, p, "a", ttl(100), tags("Product:1"))
	set(t, p, "b", ttl(100), tags("Product:2"))
	before := gen("b")
	clearTags(t, p, false, "Product:1")
	// same scope: revalidated once, the new generation is recorded
	expect(t, p, map[string]bool{"b": true})
	time.Sleep(200 * time.Millisecond)
	if gen("b") == before {
		t.Fatal("generation not recorded")
	}
	// a clear that rotates nothing keeps the generations
	gens := fmt.Sprint(rc.HGetAll(ctx, prefix+"gens").Val())
	clearTags(t, p, false, "Product:404")
	if got := fmt.Sprint(rc.HGetAll(ctx, prefix+"gens").Val()); got != gens {
		t.Fatalf("generations changed: %s", got)
	}
	// the generations are lost
	rc.Del(ctx, prefix+"gens")
	expect(t, p, map[string]bool{"b": true})
	// a new generation is not trusted with version keys that existed before
	set(t, p, "c", ttl(100), tags("Product:2"))
	if g := gen("c"); g == "" || !json.Valid([]byte(g)) || g[len(g)-3:] != `_"}` {
		t.Fatalf("generation %s", g)
	}
	expect(t, p, map[string]bool{"c": true})

	// version keys outlive the entries: at least 7 days, none without a TTL
	if s := rc.TTL(ctx, prefix+"tv:Product:2").Val(); s < 7*24*time.Hour-time.Minute {
		t.Fatalf("version ttl %v", s)
	}
	set(t, p, "forever", ttl(0), tags("Forever:1"))
	if s := rc.TTL(ctx, prefix+"tv:Forever:1").Val(); s != -1 {
		t.Fatalf("version ttl %v", s)
	}
	if u := rc.HGet(ctx, prefix+"forever", "until").Val(); u != "inf" {
		t.Fatalf("until %s", u)
	}
}

func TestTagVersionsGetByTags(t *testing.T) {
	prefix := "mc-test-bytags:"
	p, _ := tagProvider(t, prefix)
	count := func(names ...string) int {
		t.Helper()
		v, err := p.Get(context.Background(), "", names)
		if err != nil {
			t.Fatal(err)
		}
		l, ok := v.([]any)
		if !ok {
			t.Fatalf("got %v", v)
		}
		return len(l)
	}
	set(t, p, "a", ttl(100), tags("Product:1"))
	set(t, p, "b", ttl(100), tags("Product:2", "Product:1"))
	set(t, p, "c", ttl(100), tags("Customer:1"))
	if n := count("Product:1", "Product:2"); n != 2 {
		t.Fatalf("%d entries", n)
	}
	clearTags(t, p, false, "Product:2")
	if n := count("Product:1"); n != 1 {
		t.Fatalf("%d entries after the clear", n)
	}
	if n := count("Nothing:1"); n != 0 {
		t.Fatalf("%d entries", n)
	}
	for i := 0; i < 1200; i++ { // more than one SCAN batch
		set(t, p, fmt.Sprintf("many-%d", i), ttl(100), tags("Many:1"))
	}
	if n := count("Many:1"); n != 1200 {
		t.Fatalf("%d entries", n)
	}
}

// TestTagVersionsInteropWithNode: entries written by the upstream provider
// (Node.js) are served and invalidated by Go, together with those of Go.
func TestTagVersionsInteropWithNode(t *testing.T) {
	prefix := "mc-test-interop:"
	p, _ := tagProvider(t, prefix)
	ref := os.Getenv("MEDUSA_REFERENCE_DIR")
	if ref == "" {
		cur, _ := filepath.Abs(".")
		for {
			ref = filepath.Join(cur, "reference/medusa")
			if _, err := os.Stat(ref); err == nil || filepath.Dir(cur) == cur {
				break
			}
			cur = filepath.Dir(cur)
		}
	}
	if _, err := os.Stat(filepath.Join(ref, "packages/modules/providers/caching-redis/dist")); err != nil {
		t.Skip("built reference not available")
	}
	node := func(entries []any, clear []string, get ...string) map[string]any {
		t.Helper()
		input, _ := json.Marshal(map[string]any{"prefix": prefix, "tag": tagTestTag, "entries": entries, "clear": clear, "get": get})
		cmd := exec.Command("node", "testdata/interop.js", ref, os.Getenv("MEDUSA_TEST_REDIS_URL"), string(input))
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("node: %v %s", err, out)
		}
		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("node output %s", out)
		}
		return got
	}
	set(t, p, "go", ttl(3600))
	got := node([]any{map[string]any{"key": "node", "ttl": 3600}}, nil, "go", "node")
	if got["go"] == nil || got["node"] == nil {
		t.Fatalf("node reads %v", got)
	}
	expect(t, p, map[string]bool{"go": true, "node": true})
	clearTags(t, p, true, tagTestTag)
	expect(t, p, map[string]bool{"go": false, "node": false})
	set(t, p, "go", ttl(3600))
	if got := node(nil, []string{tagTestTag}, "go"); got["go"] != nil {
		t.Fatalf("node reads %v after its clear", got)
	}
	expect(t, p, map[string]bool{"go": false})
}

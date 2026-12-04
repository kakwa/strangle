// Live tests against a real Vault, exercising the same HTTP surface the
// server uses at runtime (AppRole login and KV v2 read). KV secrets are
// seeded directly over the wire (testutil.SeedKV), since the client is
// read-only. They are gated on the STRANGLE_TEST_VAULT_* environment
// variables, set up by make start-deps or the CI vault service, and skip
// otherwise.
package vault_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/kakwa/strangle/common/vault"
	"github.com/kakwa/strangle/tests/testutil"
)

func TestLiveVaultKVRoundTrip(t *testing.T) {
	vc := testutil.VaultClient(t)
	ctx := context.Background()
	path := fmt.Sprintf("projects/live-%d", os.Getpid())

	want := map[string]string{"alpha": "one", "beta": "two"}
	testutil.SeedKV(t, path, want)
	got, err := vc.ReadKV(ctx, path)
	if err != nil {
		t.Fatalf("ReadKV: %v", err)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("ReadKV[%q] = %q, want %q", k, got[k], v)
		}
	}

	missing := fmt.Sprintf("projects/missing-%d", os.Getpid())
	if _, err := vc.ReadKV(ctx, missing); !errors.Is(err, vault.ErrNotFound) {
		t.Errorf("ReadKV(missing path) error = %v, want ErrNotFound", err)
	}
}

// TestLiveVaultConcurrentReads exercises the AppRole token cache under
// concurrent use; run with -race.
func TestLiveVaultConcurrentReads(t *testing.T) {
	vc := testutil.VaultClient(t)
	ctx := context.Background()
	path := fmt.Sprintf("projects/race-%d", os.Getpid())
	testutil.SeedKV(t, path, map[string]string{"x": "y"})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := vc.ReadKV(ctx, path); err != nil {
				t.Errorf("ReadKV: %v", err)
			}
		}()
	}
	wg.Wait()
}

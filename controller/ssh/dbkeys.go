package ssh

import (
	"context"
	"fmt"
	"time"

	"github.com/kakwa/strangle/model"
	"golang.org/x/crypto/ssh"
)

// NewStoredKeyProvider returns a signer provider that offers every private
// key registered in the database for one collection. The keys are read on
// each dial, so keys added or removed through the API take effect on the
// next connection without a restart.
//
// The org and collection names resolve to the collection row lazily on every
// dial: the row is created by the master's startup sync, which can finish
// after an early-starting worker has opened its store.
func NewStoredKeyProvider(st store.Store, org, collection string) SignerProvider {
	return &storedKeyProvider{store: st, org: org, collection: collection}
}

type storedKeyProvider struct {
	store      store.Store
	org        string
	collection string
}

func (p *storedKeyProvider) Signers(ep Endpoint) ([]ssh.Signer, time.Time, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	id, err := p.store.CollectionID(ctx, p.org, p.collection)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("resolve collection %q: %w", p.collection, err)
	}
	keys, err := p.store.ListSSHKeys(ctx, id)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("list stored ssh keys: %w", err)
	}

	signers := make([]ssh.Signer, 0, len(keys))
	for _, k := range keys {
		var signer ssh.Signer
		if k.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(k.PrivateKey), []byte(k.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(k.PrivateKey))
		}
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("stored key %q: %w", k.Name, err)
		}
		signers = append(signers, signer)
	}
	return signers, time.Time{}, nil
}

func (p *storedKeyProvider) Close() error { return nil }

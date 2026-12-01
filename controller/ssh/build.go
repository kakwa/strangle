package ssh

import (
	"fmt"

	"github.com/kakwa/strangle/config"
)

// BuildMulti creates one SSH manager per playbook, and a dispatcher over
// them. Every playbook runs through the strangle_ssh connection, so a
// manager exists for each one regardless of the options it configures;
// credentials may come from static configuration or from additional signer
// providers registered per scope.
//
// The optional keyProviders map registers, per playbook scope
// (<target>/<playbook>), an additional signer provider such as the
// per-collection key store in the database. A nil map leaves every manager
// on its static credentials.
//
// Both the master (for the host-key approval API, which never dials) and
// every worker (for the connections themselves) build their own Multi from
// the same target configuration; host-key trust decisions are shared through
// database rows scoped by collection. hostKeyDB may be nil for callers that
// only use file-based host-key policies.
func BuildMulti(targets []cfg.TargetConfig, keyProviders map[string]SignerProvider, hostKeyDB HostKeyDB) (*Multi, error) {
	managers := map[string]*Manager{}
	for _, t := range targets {
		org := t.Org
		if org == "" {
			org = cfg.DefaultOrg
		}
		for _, pb := range t.Playbooks {
			var opts []ManagerOption
			if provider, ok := keyProviders[pb.SSHKey()]; ok && provider != nil {
				opts = append(opts, WithSigners(provider))
			}
			opts = append(opts, WithHostKeys(hostKeyDB, org, t.Name))
			mgr, err := New(pb.Options.SSH, opts...)
			if err != nil {
				return nil, fmt.Errorf("target %q playbook %q: %w", t.Name, pb.Name, err)
			}
			managers[pb.SSHKey()] = mgr
		}
	}
	return NewMulti(managers)
}

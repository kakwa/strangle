---
id: reference-facts
title: 'Facts reference'
---

# Facts reference

Strangle stores the latest `ansible_facts` blob for each host record. A run
that returns no facts leaves the previous snapshot in place.

Facts follow the host identity: project, host name, playbook and inventory.
The same hostname seen by different playbooks or inventories can have separate
snapshots.

View them in the UI under the host's _Ansible Facts_ tab, or in the host record
returned by `GET /api/v1/projects/{project}/hosts` and host detail endpoints.
There is no dedicated facts endpoint. Secret values in facts are masked like
other output.

## Cross-host facts: `external_facts`

A playbook can opt in to reading **another host's** facts with the per-playbook
`external_facts` option in `strangle.yml`:

```yaml
playbooks:
  - name: site
    hosts: all
    external_facts: true
```

When it is on, the worker collects the stored facts of every host of the
project and injects them into the run as a single `external_fact` variable,
keyed by host name:

```yaml
external_fact:
  host1:
    monitoring_url: http://stuff.local
  host2: ...
```

The playbook then reads `{{ external_fact.host1.monitoring_url }}` (or
`external_fact[host1]['monitoring_url']`) — for example, to wire monitoring
targets gathered on one node into a play that runs on the others.

Only the latest snapshot per host is injected, and only for hosts of the same
project; hosts without stored facts are omitted. When no host has facts, the
variable is simply absent and the run is unchanged.

Limitations:

- Only the latest snapshot is kept; no filtering or history.
- `gather_facts: false` does not update the snapshot.

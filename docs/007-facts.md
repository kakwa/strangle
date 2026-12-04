# 007. Facts

Strangle stores the latest `ansible_facts` blob for each host record. A run that returns no facts leaves the previous snapshot in place.

Facts follow the host identity: project, host name, playbook and inventory. The same hostname seen by different playbooks or inventories can have separate snapshots.

View them in the UI under the host's *Ansible Facts* tab, or in the host record returned by `GET /api/v1/projects/{project}/hosts` and host detail endpoints. There is no dedicated facts endpoint. Secret values in facts are masked like other output.

Limitations:

- Playbooks cannot read another host's facts.
- Only the latest snapshot is kept; no filtering or history.
- `gather_facts: false` does not update the snapshot.

Cross-host facts injection (`external_fact[...]`) is planned, not implemented.

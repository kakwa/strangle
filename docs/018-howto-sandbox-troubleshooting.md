---
id: howto-sandbox-troubleshooting
title: 'Troubleshoot sandboxing'
---

# Troubleshoot sandboxing

Strangle isolates each project in its own space, relying on
[Landlock](https://landlock.io/) Linux Kernel sandboxing applied per worker.
When a run fails because a file cannot be read, written or executed, adjust
the allowlist in `server.yml` with the parameters below.

| Parameter             | Default | Example                 | Description                                                                |
| --------------------- | ------- | ----------------------- | -------------------------------------------------------------------------- |
| `sandbox.enabled`     | `true`  | `false`                 | Enable Landlock worker isolation.                                          |
| `sandbox.read_allow`  | —       | `[/opt/roles]`          | Extra readable paths, including any `/etc` entries beyond the default set. |
| `sandbox.write_allow` | —       | `[/var/cache/strangle]` | Extra writable paths.                                                      |
| `sandbox.exec_allow`  | —       | `[/usr/bin/pvesh]`      | Extra executable binaries.                                                 |

```yaml
sandbox:
  enabled: true
  read_allow:
    - /opt/roles # extra readable paths (also for /etc entries, e.g. /etc/machine-id)
  write_allow:
    - /var/cache/strangle # extra writable paths; the checkout stays read-only
  exec_allow:
    - /usr/bin/pvesh # extra executable binaries
```

> [!TIP]
> Troubleshooting sandbox access issues can be tedious. To more easily analyze issues, install `auditd` and inspect `/var/log/audit/audit.log`

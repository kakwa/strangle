---
id: demo-setup
title: 'Demo setup'
---

# Demo setup

This tutorial walks you through a minimal Strangle setup: one server, one demo
project and a playbook that pushes a file into `/tmp/`.

By the end, Strangle will run the playbook on a schedule,
record every run and keep the project in sync for you.

The setup is intentionally as small as possible: a SQLite database (no server
to install), authentication disabled and a local-connection playbook (no SSH
target needed).

Every simplification is flagged; see the how-to guides for the
production-grade versions.

## What you will build

```text
strangle-demo/
├── server.yml      # the server configuration
├── project.yml     # the project list
└── demo/           # one Ansible project
    ├── inventory.ini
    ├── site.yml    # the playbook: pushes a file into /tmp/
    └── strangle.yml
```

## Prerequisites

- A Debian/Ubuntu-like machine (or equivalent packages). `ansible` and
  `python3` are needed at runtime.
- The build dependencies:

```sh
sudo apt install ansible build-essential git golang-go nodejs npm pkg-config python3 python3-dev
```

## 1. Build Strangle

Clone the repository:

```sh
git clone https://github.com/kakwa/strangle
cd strangle
```

Run make rom the repository root:

```sh
make build
```

This compiles `./bin/strangle-server` (the UI is built and embedded into the
binary).

## 2. Create the demo project

Create a `strangle-demo/demo` directory inside the repository checkout:

```bash
mkdir -p strangle-demo/demo/
```

Create a basic Ansible inventory & playbook:

```ini
# strangle-demo/demo/inventory.ini
localhost ansible_connection=local
```

```yaml
# strangle-demo/demo/site.yml
- name: Push a file into /tmp
  hosts: localhost
  gather_facts: true
  tasks:
    - name: Write the demo file
      ansible.builtin.copy:
        dest: /tmp/strangle-demo.txt
        content: "Hello from Strangle!\nGenerated on {{ ansible_date_time.iso8601 }}\n"
        mode: '0644'
```

Create the `strangle.yml` telling how Strangle should run the playbook:

```yaml
# strangle-demo/demo/strangle.yml
playbooks:
  - name: demo
    playbook: site.yml
    inventory: inventory.ini
    schedule: '@every 1m'
```

`strangle.yml` declares how Strangle runs the project's playbooks:
here one playbook named `demo`, run every minute.

The resource should change every time since it includes the current date.

## 3. Create the server configuration

Generate an encryption key — Strangle always encrypts sensitive material at
rest and refuses to start without one:

```sh
openssl rand -base64 32
```

Then write the two Strangle Server configuration files:

```yaml
# strangle-demo/server.yml
listen_addr: ':8080' # API and UI address
log_level: info

# Fallback schedule for playbooks that declare none.
schedule: '@every 1m'

# SQLite keeps the demo self-contained: no database server to install.
# The queue and the store share this DSN. SQLite is experimental (fine for
# local demos); use PostgreSQL for anything serious — see
# [Set up Base Strangle Server](./010-howto-server-setup.md).
database:
  dsn: sqlite://strangle-demo.db

# Required: base64 AES key generated above.
encryption:
  key: <paste-the-openssl-output>

# Since we don't go through ssh, we need to disable the sandbox.
# In production, keep it enabled, and use ssh.
sandbox:
  enabled: false

# Development only: open the API without any login. Every real setup enables
# at least one login backend instead — see
# [Set up LDAP authentication](./013-howto-ldap-auth.md).
auth_disable: true
```

> [!IMPORTANT]
> In production, re-enable sandboxing

```yaml
# strangle-demo/project.yml
projects:
  - name: demo
    path: ./demo # resolves relative to strangle-demo/project.yml
```

## 4. Start the server

From inside `strangle-demo/`:

```sh
./bin/strangle-server serve -s strangle-demo/server.yml -p strangle-demo/project.yml
```

## 5. Watch it run

Open `http://localhost:8080` in your browser. After the first cron tick (up to
a minute), the `demo` playbook shows up in the project's run history: the first
run reports _changed_ (the file is created), later runs report _ok_.

Verify the playbook did its job:

```sh
cat /tmp/strangle-demo.txt
# Hello from Strangle!
Generated on 2026-12-11T20:10:31Z
```

## What's next

- [Ansible Documention](https://docs.ansible.com/) — If you are not familiar with Ansible, checkout their `Getting Started` section.
- [Set up Base Strangle Server](./010-howto-server-setup.md) — toward a more production-ready setup:
  database (move off SQLite to PostgreSQL), auth, workers, retention, TLS, etc.
- [Set up SSH](./015-howto-ssh-host-keys.md) — configure ssh keys and run playbooks against real hosts.
- [server.yml reference](./022-reference-server-yml.md) — every configuration parameters.

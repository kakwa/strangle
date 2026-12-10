---
id: demo-setup
title: 'Demo setup'
---

# Demo setup

This tutorial walks you through a minimal Strangle setup: one server, one demo
project and a playbook that pushes a file into `/tmp/`. By the end, Strangle
will run the playbook on a schedule, record every run and keep the project in
sync for you.

The setup is intentionally as small as possible: a SQLite database (no server
to install), authentication disabled and a local-connection playbook (no SSH
target needed). Every simplification is flagged; see the how-to guides for the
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
sudo apt install ansible build-essential golang-go nodejs npm pkg-config python3 python3-dev
```

## 1. Build Strangle

From the repository root:

```sh
make build
```

This compiles `./bin/strangle-server` (the UI is built and embedded into the
binary).

## 2. Create the demo project

Create a `strangle-demo/` directory inside the repository checkout (so the
built binary is nearby) and fill in the three project files:

```ini
# strangle-demo/demo/inventory.ini
localhost ansible_connection=local
```

```yaml
# strangle-demo/demo/site.yml
- name: Push a file into /tmp
  hosts: localhost
  gather_facts: false
  tasks:
    - name: Write the demo file
      ansible.builtin.copy:
        dest: /tmp/strangle-demo.txt
        content: "Hello from Strangle!\n"
        mode: '0644'
```

```yaml
# strangle-demo/demo/strangle.yml
playbooks:
  - name: demo
    playbook: site.yml
    inventory: inventory.ini
    schedule: '@every 1m'
```

`strangle.yml` declares how Strangle runs the project's playbooks: here one
playbook named `demo`, run every minute. Jobs wait for their first cron tick;
there is no startup run, so expect up to a minute before the first result.

## 3. Create the server configuration

Generate an encryption key — Strangle always encrypts sensitive material at
rest and refuses to start without one:

```sh
openssl rand -base64 32
```

Then write the two configuration files:

```yaml
# strangle-demo/server.yml
listen_addr: ':8080' # API and UI address
log_level: info

# Fallback schedule for playbooks that declare none.
schedule: '@every 1m'

# SQLite keeps the demo self-contained: no database server to install.
# The queue and the store share this DSN. SQLite is experimental (fine for
# local demos); use PostgreSQL for anything serious — see
# [Set up the database](./011-howto-database.md).
database:
  dsn: sqlite://strangle-demo.db

# Required: base64 AES key generated above.
encryption:
  key: <paste-the-openssl-output>

# Development only: open the API without any login. Every real setup enables
# at least one login backend instead — see
# [Set up LDAP authentication](./012-howto-ldap-auth.md).
auth_disable: true
```

(The Landlock worker sandbox is on by default and already allows writes to
`/tmp`, so the playbook needs no extra configuration.)

```yaml
# strangle-demo/project.yml
projects:
  - name: demo
    path: ./demo # relative paths resolve against this file
```

## 4. Start the server

From inside `strangle-demo/`:

```sh
../bin/strangle-server serve -s server.yml -p project.yml
```

## 5. Watch it run

Open `http://localhost:8080` in your browser. After the first cron tick (up to
a minute), the `demo` playbook shows up in the project's run history: the first
run reports _changed_ (the file is created), later runs report _ok_.

Verify the playbook did its job:

```sh
cat /tmp/strangle-demo.txt
# Hello from Strangle!
```

Edit `strangle-demo/demo/site.yml` (for example change the message) and watch
the next run pick the change up — no restart needed.

## What's next

- [Set up key server parameters](./010-howto-server-setup.md) — the real
  `server.yml`: database, auth, workers, retention, TLS.
- [Set up the database](./011-howto-database.md) — move off SQLite to
  PostgreSQL.
- [Set up SSH](./013-howto-ssh.md) — run playbooks against real hosts.
- [server.yml reference](./020-reference-server-yml.md) — every configuration key.

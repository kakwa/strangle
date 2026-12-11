---
id: reference-cli
title: 'Command line'
---

# Command line

## Help

```sh
strangle-server help
strangle-server [command] --help
```

## Starting Strangle Server

```sh
strangle-server serve -s path/to/server.yml -p path/to/project.yml
```

# Managing local users

Create:

```sh
strangle-server user -s path/to/server.yml add <USER_NAME> --role <ROLE> [--password-stdin]
```

Update:

```sh
strangle-server user update <USER_NAME> --role <ROLE> [--password-stdin]
```

List:

```sh
strangle-server user list
```

Remove:

```sh
strangle-server user remove <USER_NAME>
```

## Workers

> **Warning:** the `worker` subcommand is started by the master process,
> not for direct use. Run it only as an internal child of `serve`.

```sh
strangle-server worker --socket ... --worker-id ... [-s server.yml -p project.yml ...]
```

## Shell completion

```sh
strangle-server completion bash|zsh|fish|powershell > completion-script
```

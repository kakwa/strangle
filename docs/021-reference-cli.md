---
id: reference-cli
title: 'Command line'
---

# Command line

Help:

```sh
strangle-server help
```

Starting Strangle:

```sh
strangle-server serve -s path/to/server.yml -p path/to/project.yml
```

Managing local users:

```sh
strangle-server user add admin42 --password-stdin
strangle-server user list
strangle-server user remove admin42
```

For the configuration file keys, see the [server.yml reference](./022-reference-server-yml.md).

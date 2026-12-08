# 007. Encryption at rest

Strangle encrypts the sensitive material it stores in the database: secret values (including the rotation `__old_values__` companions) and SSH private keys with their passphrases. This is always on — `encryption.key` is required and the server refuses to start without it.

## Configuration

Set a symmetric key under the top-level `encryption` block of `server.yml`:

```yaml
encryption:
  key: YWVzMjU2LWtleS1oZXJlPT0=   # base64 of a 16, 24 or 32 byte key
```

The key is base64-encoded and must be 16 (AES-128), 24 (AES-192) or 32 (AES-256) bytes. Generate one with:

```sh
openssl rand -base64 32
```

The key is read once at startup and kept in memory; strangle never writes it back to the database.

## Format

Values are encrypted with AES-GCM and stored as:

```
strangle:<base64(nonce | ciphertext)>
```

The `strangle:` prefix marks an encrypted value. Strangle never stores sensitive material in clear, so every non-empty value it writes carries the prefix. A stored value without the prefix (for example a row from a database created before encryption) is rejected on read with an error rather than returned as-is. A prefixed value that does not decrypt (for example after a key change) is likewise an error rather than silent garbage; empty values are stored empty.

Because the nonce is fresh on every write, re-saving an unchanged value produces a different ciphertext; that is expected.

## Key rotation

There is no automatic re-encryption. To rotate the key, decrypt the affected values with the old key, re-encrypt them with the new one, and point `encryption.key` at the new key. Mixed stores (some rows under the old key, some under the new) are not readable; plan the switch as a maintenance window or script the re-encryption.

## What is encrypted

- Secret `value` columns, and the whole `__old_values__` companion blobs.
- SSH key `private_key` and `passphrase` columns.

Everything else — usernames, project metadata, run output, host records — is stored unencrypted; protect the database itself as well, encryption at rest is an additional layer, not a replacement for volume encryption.

## Operations

The key must stay secret: anyone holding the database **and** the key can read every stored secret and SSH key. Keep it in the same protection domain as the server's other credentials, and prefer a dedicated key per installation.

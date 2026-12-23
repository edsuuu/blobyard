# balde

[Português](README.md)

S3-compatible object storage for a single server: one Go binary, one data folder, one disk, with a web console. Version `0.1.0-dev`.

```sh
git clone https://github.com/edsuuu/balde && cd balde
go build -o balde ./cmd/balde          # Go 1.27.5 or newer

export BALDE_ROOT_ACCESS_KEY=admin
export BALDE_ROOT_SECRET_KEY="$(openssl rand -hex 24)"
echo "$BALDE_ROOT_SECRET_KEY"
./balde serve --data ./data            # new or empty folder
```

- S3 API on `:9000` (all interfaces, no TLS unless you pass `--tls-cert` and `--tls-key`). Console on `127.0.0.1:9001`. The console interface and server messages are in Portuguese.
- Use path-style addressing, or start with `--domain` for virtual-host style. With AWS CLI v1, set `signature_version = s3v4` for presigned URLs.
- Tested with AWS SDK for Go v2, AWS CLI v1, SDK for JavaScript v3 and SDK for PHP v3: see the [compatibility matrix](docs/compatibilidade.md) (in Portuguese).
- Every block is checked against its SHA-256 on each read. Back up `index.db` and `seg/` taken at the same moment, with the server stopped.

## Known limits

- One node, one disk, no redundancy. Corruption is detected, not repaired.
- Real power loss was not tested. Linux has only been compiled so far; running it depends on CI, which has not run yet.
- Clients other than the four above (AWS CLI v2 included) and migration from MinIO are untested.
- A long GET of a multipart object may be cut if the object is overwritten or deleted meanwhile.
- Concurrent large uploads can exceed the free-space reserve.
- After an index I/O error the server refuses writes until restarted.
- No hot backup, and the index cannot be rebuilt from the segments.
- The console was tested only in Chrome, without a screen reader. Signing in again in the same browser does not end the previous session on the server, which lasts up to 12 hours.
- No Windows, SigV2, SigV4A, CORS, public buckets, metrics, lifecycle, IAM or server-side encryption.

Licensed under [Apache-2.0](LICENSE).

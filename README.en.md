# blobyard

[Português](README.md)

S3-compatible object storage for a single server: one Go binary, one data folder, one disk, with a web console. Version `0.1.0-dev`.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/evidencias/design/top-1440-dark.webp">
  <img src="docs/evidencias/design/top-1440-light.webp" width="1440" alt="The blobyard page: a container yard seen from above, three blocks split by roads, with the title painted on the middle road.">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/media/objects-dark.png">
  <img src="site/media/objects-light.png" width="1440" alt="The console on a bucket: path at the top, full-width object table and, on the right edge, the yard as a miniature of the list.">
</picture>

```sh
git clone https://github.com/edsuuu/blobyard && cd blobyard
go build -o blobyard ./cmd/blobyard          # Go 1.27.5 or newer

export BLOBYARD_ROOT_ACCESS_KEY=admin
export BLOBYARD_ROOT_SECRET_KEY="$(openssl rand -hex 24)"
echo "$BLOBYARD_ROOT_SECRET_KEY"
./blobyard serve --data ./data            # new or empty folder
```

- S3 API on `:9000` (all interfaces, no TLS unless you pass `--tls-cert` and `--tls-key`). Console on `127.0.0.1:9001`. The console interface and server messages are in Portuguese.
- Use path-style addressing, or start with `--domain` for virtual-host style. With AWS CLI v1, set `signature_version = s3v4` for presigned URLs.
- Tested with AWS SDK for Go v2, AWS CLI v1, SDK for JavaScript v3 and SDK for PHP v3: see the [compatibility matrix](docs/compatibilidade.md) (in Portuguese).
- Every block is checked against its SHA-256 on each read. Back up `index.db` and `seg/` taken at the same moment, with the server stopped.

## Known limits

- One node, one disk, no redundancy. Corruption is detected, not repaired.
- Real power loss was not tested. On Linux the test suite runs in CI (Ubuntu) only; the full matrix and the measurements are from macOS.
- Clients other than the four above and migration from MinIO are untested.
- A long GET of a multipart object may be cut if the object is overwritten or deleted meanwhile.
- Concurrent large uploads can exceed the free-space reserve.
- After an index I/O error the server refuses writes until restarted.
- No hot backup, and the index cannot be rebuilt from the segments.
- The console is tested in Playwright's Chromium, Firefox and WebKit, from 320 to 1920 px. Safari itself, real devices and screen readers were not tested. Signing in again in the same browser does not end the previous session on the server, which lasts up to 12 hours.
- No Windows, SigV2, SigV4A, CORS, public buckets, metrics, lifecycle, IAM or server-side encryption.

Licensed under [Apache-2.0](LICENSE).

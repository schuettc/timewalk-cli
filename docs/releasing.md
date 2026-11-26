# Releasing timewalk

timewalk ships the way lwc-cli ships: a `v*` tag runs `.github/workflows/release.yml`, which builds with goreleaser, signs and notarizes the macOS builds with quill, and publishes to the `TimewalkGet` stack's bucket behind `https://get.timewalk.gg`.

## Install

```sh
curl -fsSL https://get.timewalk.gg | sh                       # macOS, Linux
curl -fsSL https://get.timewalk.gg | sh -s -- --channel dev
iwr https://get.timewalk.gg/install.ps1 -useb | iex           # Windows
timewalk update                                               # later: the newest release of your channel
```

Both installers check the binary's SHA-256 against the manifest before installing it. `timewalk update` does the same before it swaps the binary.

## Channels and tags

- `v0.2.0` is a stable release. It publishes `latest.json` and `dev/latest.json`.
- `v0.2.0-dev.1` is a dev release. It publishes `dev/latest.json` only, so stable users never get it.
- Use `v*` tags only. goreleaser OSS can't parse prefixed tags, and the release role only trusts `refs/tags/v*`.
- A dev install remembers its channel in `~/.timewalk/config.json`. `timewalk update --channel stable` switches back.

The bucket holds:

| Key | What |
|---|---|
| `latest.json`, `dev/latest.json` | `{"version": ..., "binaries": {"<os>_<arch>": {"url", "sha256"}}}`, from `scripts/make-manifest.sh` |
| `timewalk_<version>_<os>_<arch>[.exe]` | the binaries, under versioned names, never overwritten |
| `install.sh`, `install.ps1` | the installers; `/` serves `install.sh` |

CloudFront caches the manifests and installers for a minute at most, and the workflow invalidates them after each release anyway.

## Values baked into each build

goreleaser's ldflags set `internal/buildinfo`: `Version` from the tag, and `Channel`, `Issuer`, `ClientID` and `APIURL` from `release/<channel>.conf`. The workflow picks the file from the tag's channel and appends it to the job's environment. These values are public (the CLI is a public OAuth client with no secret), so they're committed.

- **Placeholder:** `TIMEWALK_CLIENT_ID=TBD` in both files. Set it to the Clerk application's client id once it exists. Until then the workflow warns, and the build can't sign in.
- `release/dev.conf` currently holds the same values as `release/stable.conf`. Stable releases also publish `dev/latest.json`, so a dev user moves between dev and stable builds. Don't point dev builds at another Clerk instance until stable releases stop publishing to dev, or dev users will be signed out at every switch.

To build locally as the workflow does:

```sh
set -a; . release/stable.conf; set +a
QUILL_SIGN_P12= QUILL_SIGN_PASSWORD= QUILL_NOTARY_ISSUER= QUILL_NOTARY_KEY_ID= QUILL_NOTARY_KEY= \
  goreleaser release --snapshot --clean
```

## Repo settings

The release needs these on schuettc/timewalk-cli:

| Name | Kind | Value |
|---|---|---|
| `AWS_ROLE_ARN_RELEASE` | secret | `TimewalkGet`'s `ReleaseRoleArn` output |
| `GET_BUCKET_NAME` | variable | `TimewalkGet`'s `BucketName` output |
| `GET_DISTRIBUTION_ID` | variable | `TimewalkGet`'s `DistributionId` output |
| `QUILL_SIGN_P12`, `QUILL_SIGN_PASSWORD` | secrets | the shared Developer ID certificate (as in lwc-cli and bettor-help-cli) |
| `QUILL_NOTARY_ISSUER`, `QUILL_NOTARY_KEY_ID`, `QUILL_NOTARY_KEY` | secrets | the App Store Connect API key |

The workflow stops early, naming what's missing, when the role, bucket or distribution isn't set. Without `QUILL_SIGN_P12`, the macOS builds ship unsigned instead of the release failing.

Read the outputs with:

```sh
aws cloudformation describe-stacks --stack-name TimewalkGet --region us-east-1 \
  --query 'Stacks[0].Outputs' --output table
```

## Signing and notarization secrets

- `QUILL_SIGN_P12` must be a clean single-key-bag pkcs12. A keychain export usually isn't, so re-export it through openssl first.
- `QUILL_NOTARY_KEY` (the notary `.p8`) must be base64-encoded in the secret.

## Certificate expiry: 2027-02-01

The Developer ID Application cert in `QUILL_SIGN_P12` expires 2027-02-01, and it's shared with lwc-cli and bettor-help-cli. When it's renewed, update the secret here too. Releases already shipped stay valid.

## Checking a release

```sh
curl -fsSL https://get.timewalk.gg/latest.json       # names the tag's version
curl -fsSL https://get.timewalk.gg/dev/latest.json
```

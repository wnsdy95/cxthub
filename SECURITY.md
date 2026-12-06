# Security policy

CXTHub stores coding-agent conversations and may process sensitive repository
context. Treat suspected vulnerabilities as confidential.

## Reporting a vulnerability

Do not open a public issue. Use GitHub private vulnerability reporting:

`Security` → `Advisories` → `Report a vulnerability`

Include the affected version or commit, impact, reproduction steps, and a
minimal proof of concept. Remove real credentials, private source code,
personal data, and agent transcripts.

The maintainers will acknowledge reports on a best-effort basis, investigate
them, and coordinate disclosure after a fix is available. This alpha project
has no paid bug bounty and makes no response-time guarantee.

## Supported versions

Security fixes target the latest release and `main`.

| Version | Supported |
|---|---|
| Latest release | Yes |
| `main` | Development support |
| Older releases | No |

## Release keys

From v0.3.2, every cxt release carries a release statement,
`cxt-release.txt`, which names the version and tag and lists the sha256 of
each platform's archive and of the `cxt` program inside it, and
`cxt-release.txt.sig`, an OpenSSH signature of it in the namespace
`cxt-release`. A release may also carry `cxt-release.txt.bridge.sig`, a
signature by a second key while a key is being changed. `cxt-release.txt`
lists the four macOS and Linux platforms. Every release signed since
Windows support was added also carries `cxt-release-2.txt`, which lists every
platform the release builds (Windows from cxt 0.4.0 on), with
`cxt-release-2.txt.sig` (and `.bridge.sig`), signed by the same keys in the
same namespace
([its format](docs/RELEASING.md#cxt-release-2txt-every-platform)).

The owner signs each statement on the owner's own computer, with a FIDO
security key or a passphrase-protected key file, and only after rebuilding the
tag and finding the programs byte-identical to the ones the Release workflow
built. Continuous integration never holds a release key. cxt installs a
release by itself only when one of its signatures verifies with a key cxt
was built with and both checksums match.

The release keys are listed in
[`distrib/allowed_signers`](distrib/allowed_signers). Their fingerprints:

| Key | Type | Fingerprint |
|---|---|---|
| cxt release key 1 | ssh-ed25519 (a key file) | `SHA256:PX8UFqNoCcuDHCDMClJi/WFSMvEvUBeE63znHCtd3jA` |
| cxt release key 2 (offline backup) | ssh-ed25519 (a key file) | `SHA256:OJJFwGQGByquz9ZO15s/8I1/W1tuB+aamdeIat1S/Q0` |

Releases before v0.3.2 are not signed. A key that is not in this table is
not a release key, whatever a release or a message says.

### Checking a release by hand

Download the statement, its signature and the archive for your platform into
an empty directory, here v0.3.2 for Linux on amd64:

```bash
tag=v0.3.2 asset=cxt_linux_amd64
mkdir cxt-check && cd cxt-check
for file in cxt-release.txt cxt-release.txt.sig "$asset.tar.gz"; do
  curl -fsSLO "https://github.com/wnsdy95/cxthub/releases/download/$tag/$file"
done
curl -fsSL -o allowed_signers https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/allowed_signers
```

1. Check the signature, and that its key fingerprint is in the table above:

   ```bash
   ssh-keygen -Y verify -f allowed_signers -I cxt-release -n cxt-release -s cxt-release.txt.sig < cxt-release.txt
   ```

   It must print `Good "cxt-release" signature for cxt-release with ... key
   SHA256:...`. If the release has a `cxt-release.txt.bridge.sig`, either
   signature is enough.

2. Check that the statement is for the version you downloaded: its `version`
   and `tag` lines must name it.

   ```bash
   head -n 4 cxt-release.txt
   ```

3. Check the archive and the program inside it (on macOS, use
   `shasum -a 256 -c` instead of `sha256sum -c`):

   ```bash
   awk -v name="$asset.tar.gz" '$1 == "archive" && $3 == name { print $2 "  " name }' cxt-release.txt | sha256sum -c
   tar -xzf "$asset.tar.gz" cxt
   awk -v name="$asset" '$1 == "binary" && $3 == name { print $2 "  cxt" }' cxt-release.txt | sha256sum -c
   ```

   Both must print `OK`.

On Windows, check `cxt-release-2.txt`, which lists the Windows programs, in
PowerShell. It takes the `ssh-keygen` of OpenSSH 8.1 or later. Windows'
OpenSSH Client has one (`ssh -V` says which version; the 7.7 of early Windows
10 versions cannot verify), and so does Git for Windows: to use Git's, run
`$env:Path = 'C:\Program Files\Git\usr\bin;' + $env:Path` first.

```powershell
$tag = 'v0.4.0'; $platform = 'windows_amd64'
New-Item -ItemType Directory cxt-check | Set-Location
foreach ($file in 'cxt-release-2.txt', 'cxt-release-2.txt.sig', "cxt_$platform.zip") {
  Invoke-WebRequest -UseBasicParsing -OutFile $file "https://github.com/wnsdy95/cxthub/releases/download/$tag/$file"
}
Invoke-WebRequest -UseBasicParsing -OutFile allowed_signers https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/allowed_signers
```

1. Check the signature through `cmd`: PowerShell has no `<`, and would
   change the text it pipes to a program.

   ```powershell
   cmd /c "ssh-keygen -Y verify -f allowed_signers -I cxt-release -n cxt-release -s cxt-release-2.txt.sig < cxt-release-2.txt"
   ```

   It must print `Good "cxt-release" signature for cxt-release with ... key
   SHA256:...`, with a fingerprint from the table above.

2. Check that the first four lines name the version you downloaded:
   `Get-Content cxt-release-2.txt -TotalCount 4`.

3. Check the zip and the program inside it. The platform's line is
   `platform <platform> <zip> <sha256 of the zip> cxt.exe <sha256 of cxt.exe>`:

   ```powershell
   $line = -split (Select-String -LiteralPath cxt-release-2.txt -CaseSensitive -Pattern "^platform $platform ").Line
   (Get-FileHash "cxt_$platform.zip").Hash.ToLower() -ceq $line[3]
   Expand-Archive "cxt_$platform.zip" program
   (Get-FileHash program\cxt.exe).Hash.ToLower() -ceq $line[5]
   ```

   Both must print `True`. If either prints `False`, stop: do not run that
   program or install that release, and report it as below. Otherwise, to
   install exactly that program:
   `$env:CXT_VERSION = $tag; $env:CXT_SHA256 = $line[5]; irm https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1 | iex`.

### When a check fails

- **Unknown signer.** cxt says it "did not install" a release because "the
  release on GitHub is not signed by a cxt release key", and names the
  fingerprint of the key that signed it, or `ssh-keygen -Y verify` finds no
  matching key. Do not install the release, and do not run the install script
  for it: the script checks an archive only against `checksums.txt` of the
  same release, which whoever published the release also wrote. Look up the
  fingerprint in the table above, on the main branch of this repository. If
  it is not listed, report it privately as
  [above](#reporting-a-vulnerability). Every release carries a signature by a
  key that every release of the last 12 months trusts, so a genuine release is
  unknown only to a cxt older than that. If the key is listed, check the
  release by hand as above, then install exactly what you checked, with the
  release's tag and the `binary` line of your platform:
  `curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | CXT_VERSION=<tag> CXT_SHA256=<sha256> sh`.
- **Not signed.** cxt says it "did not install" a release because "the
  release on GitHub is not signed by a cxt release key (it has no signed
  release statement)": the release has no `cxt-release.txt` or no
  `cxt-release.txt.sig`. Every release from v0.3.2 on is signed before it is
  published, so a newer release without them was not published as
  [Signing and publishing](docs/RELEASING.md#signing-and-publishing)
  describes. Do not install it, also not with the install script, and report
  it privately as [above](#reporting-a-vulnerability), with the release tag.
- **Verification failed.** A listed key's signature does not verify, a
  checksum does not match, the statement names another version, or cxt says
  it "did not install" a release because "the release on GitHub did not pass
  cxt's checks", and names the check. Do not install the release, also not
  with the install script. cxt leaves the program it runs unchanged. Report it
  privately as [above](#reporting-a-vulnerability), with the release tag,
  your platform, the output of `cxt update --check` or of the commands above,
  and the sha256 of the files you downloaded. Do not post it publicly.

cxt says each of these after a command you run, at most once a day, and
`cxt doctor` reports it as `cxt-update-failing`, while the release its last
check refused is newer than the cxt you run, whether automatic updates are on,
off, or not answered yet: with them off or not answered, cxt still looks once
a day.
Where automatic updates are off entirely (for the computer in
`/etc/cxt/update.json`, in CI, with `CXT_AUTO_UPDATE=off` or as root), only
`cxt update` and `cxt update --check` check. What cxt says of such a release
never contains an install command.

### Key change, loss and compromise

Each release carries a signature by a key that every release of the last 12
months trusts, which `scripts/sign-release.sh` checks against the key list of
the latest release and of every stable release published in the last 12
months; the offline backup key bridges a change of key
([docs/RELEASING.md](docs/RELEASING.md#changing-a-key)). If a release key is
compromised, the owner publishes a release, signed by the other key, that
removes it, and a security advisory. If every release key were lost, no cxt
could verify a new release, and each computer would need one manual install
with the install script.

### A signed release cannot be withdrawn

A release statement has no expiry, and cxt reads no list of withdrawn
releases. Anyone who can publish releases of this repository, such as a
stolen `GITHUB_TOKEN`, can publish again a signed release the owner deleted,
or keep `latest` on an older signed release; computers install it once its
auto-after has passed. They cannot choose a build the owner never signed. The
answer to a bad signed release is a higher release, published with `--urgent`
([docs/RELEASING.md](docs/RELEASING.md#immutability-and-rollback)), and
`cxt update auto off` or `/etc/cxt/update.json` on computers that must not
take it. For this reason `scripts/sign-release.sh --dry-run` signs with a
throwaway key, never with a release key.

## Operator responsibility

The repository includes a filesystem store and development authentication mode
for trusted local use. Never expose `CXT_AUTH=dev` to an untrusted network.

Internet-facing operators are responsible for TLS, production authentication,
database access, backups, secret management, network policy, rate limits,
monitoring, and timely upgrades.

The `.cxtsecrets` scrubber and pattern filters are defense in depth, not a
guarantee that a session contains no secrets. Revoke any credential that may
have entered a session or Git history.

Published fixes follow the immutable release process in
[docs/RELEASING.md](docs/RELEASING.md).

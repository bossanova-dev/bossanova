<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Viewer Devices

### `boss devices`

Manage trusted devices on your verified device roster

### `boss devices approve <request> [flags]`

Approve a device by scanning its QR or comparing both screens

**Flags:**

- `--scan` — Scanned approval URL or join payload
- `--yes` — Cannot replace comparing both screens on the code path

### `boss devices list [flags]`

List roster devices and fingerprints

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss devices pending [flags]`

List pending device join requests

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss devices request [flags]`

Request approval for this daemon with a QR and comparison code

**Flags:**

- `--label` — Device label (defaults to this machine's hostname)

### `boss devices revoke <device> [flags]`

Revoke a trusted roster device

**Flags:**

- `--yes` — Confirm revocation without prompting

### `boss viewer`

Manage local viewer device approvals

### `boss viewer approve <id> [flags]`

Approve a viewer using its browser fingerprint

**Flags:**

- `--fingerprint` — Fingerprint displayed by the viewer browser (required)

### `boss viewer list [flags]`

List viewer devices and local approvals

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table

### `boss viewer revoke <id>`

Revoke a local viewer approval

### `boss viewer status`

Show the daemon fingerprint

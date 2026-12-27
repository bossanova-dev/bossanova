<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Viewer Devices

### `boss devices`

Manage trusted devices on your verified device roster

### `boss devices approve <request> [flags]`

Approve a device by scanning its QR or comparing both screens

**Flags:**

- `--scan` — Scanned approval URL or join payload
- `--yes` — Cannot replace comparing both screens on the code path

### `boss devices fingerprint [flags]`

Print this computer's own fingerprint, to compare when you confirm it on another device

**Flags:**

- `--json` — Emit JSON instead of text

### `boss devices list [flags]`

List roster devices and fingerprints

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss devices pending [flags]`

List pending device join requests

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss devices recover [flags]`

Add this fresh daemon using your recovery phrase

**Flags:**

- `--label` — Label for the recovered daemon

### `boss devices recovery`

Set up or verify your private recovery phrase

### `boss devices recovery setup`

Show a new recovery phrase once (replaces any previous key)

### `boss devices recovery verify`

Check your phrase against the current recovery key

### `boss devices request [flags]`

Request approval for this daemon with a QR and comparison code

**Flags:**

- `--label` — Device label (defaults to this machine's hostname)

### `boss devices revoke <device> [flags]`

Revoke a trusted roster device

**Flags:**

- `--yes` — Confirm revocation without prompting

### `boss devices trust-reset [flags]`

Trust a reset of this account's devices after comparing the new device's fingerprint

**Flags:**

- `--fingerprint` — Fingerprint of the device that reset the account, as shown on that device

### `boss org`

Manage organization trust

### `boss org roster`

Manage the signed organization member roster

### `boss org roster add <user> [flags]`

Add a member after comparing their root device fingerprint

**Flags:**

- `--fingerprint` — Member's root device fingerprint, read on their trusted device
- `--role` — Role: admin or member (default: member)

### `boss org roster found`

Found the roster with this daemon's owner as first admin

### `boss org roster list`

Verify and list members, roles and roster fingerprints

### `boss org roster remove <user>`

Remove a member from the signed roster

### `boss org roster role <user> <admin|member>`

Change an active member's role

### `boss org roster trust [flags]`

Trust a roster head obtained from an existing admin, on this CLI and its daemon

**Flags:**

- `--head` — Full roster head hash copied from an existing admin's trusted list output

### `boss viewer`

Deprecated; use boss devices

### `boss viewer approve [flags]`

**Flags:**

- `--fingerprint` — Deprecated
- `--json` — Deprecated

### `boss viewer list [flags]`

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table

### `boss viewer ls [flags]`

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table

### `boss viewer revoke <viewer-id> [flags]`

**Flags:**

- `--fingerprint` — Deprecated
- `--json` — Deprecated

### `boss viewer status [flags]`

**Flags:**

- `--json` — Emit JSON instead of a table

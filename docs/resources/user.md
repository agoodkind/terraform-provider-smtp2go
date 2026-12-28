# smtp2go_user (Resource)

Manages an SMTP2GO SMTP user. Passwords use write-only attributes and never enter OpenTofu plans or state.

## Example Usage

```hcl
resource "smtp2go_user" "relay" {
  username            = "host-a-relay"
  description         = "Mail relay for host-a"
  password_wo         = ephemeral.random_password.relay.result
  password_wo_version = 1
}
```

## Schema

### Required

- `username` (String) SMTP username. Must start with a letter or digit and contain only letters, digits, periods, underscores, `@`, or hyphens. Changing this value replaces the resource.

### Optional

- `description` (String) Optional description for the SMTP user. Defaults to an empty string.
- `password_wo` (String, Sensitive, Write-Only) Write-only SMTP password omitted from plans and state. Required when creating a user or rotating the password. Requires `password_wo_version`.
- `password_wo_version` (Number) Version counter for `password_wo`. Must be at least `1`. Increment this value to rotate the password in SMTP2GO. Requires `password_wo`.

### Read-Only

- `id` (String) Resource identifier, equal to `username`.
- `status` (String) Current SMTP2GO user status, such as `allowed`.

## Import

Import an existing SMTP2GO user by username without resetting its password:

```sh
tofu import smtp2go_user.relay host-a-relay
```

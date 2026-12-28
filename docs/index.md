# smtp2go Provider

The `smtp2go` provider manages SMTP2GO SMTP users through the SMTP2GO REST API.

## Example Usage

```hcl
provider "smtp2go" {
  api_key = var.smtp2go_api_key
}
```

## Schema

### Optional

- `api_key` (String, Sensitive) SMTP2GO API key. Falls back to the `SMTP2GO_API_KEY` environment variable when unset or empty.
- `api_url` (String) SMTP2GO REST API base URL. Defaults to `https://api.smtp2go.com/v3`. HTTP is permitted only for `localhost` or a loopback IP address.

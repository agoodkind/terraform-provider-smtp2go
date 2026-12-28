# terraform-provider-smtp2go

`terraform-provider-smtp2go` is an OpenTofu provider that manages SMTP2GO SMTP users through the SMTP2GO REST API.

The provider address is `registry.tf.infra.goodkind.io/goodkind/smtp2go`.

## Prerequisites

- OpenTofu with Protocol v6 write-only attribute (`password_wo`) support.
- An SMTP2GO API key with permission to manage SMTP users.

## Configure the provider

Declare the provider from the private registry and configure `api_key` directly or through the `SMTP2GO_API_KEY` environment variable:

```hcl
terraform {
  required_providers {
    smtp2go = {
      source = "registry.tf.infra.goodkind.io/goodkind/smtp2go"
    }
  }
}

provider "smtp2go" {
  api_key = var.smtp2go_api_key
}

variable "smtp2go_api_key" {
  type      = string
  sensitive = true
}

resource "smtp2go_user" "relay" {
  username            = "host-a-relay"
  description         = "Mail relay for host-a"
  password_wo         = ephemeral.random_password.relay.result
  password_wo_version = 1
}
```

`password_wo` is a write-only attribute that OpenTofu omits from plans and state. Increment `password_wo_version` to rotate the password in SMTP2GO.

## Import an existing user

Import an existing SMTP2GO user by username without resetting its password:

```sh
tofu import smtp2go_user.relay host-a-relay
```

After import, `password_wo` and `password_wo_version` remain unset until you choose to rotate the password.

## Build and test

Run `make help` to list every build, lint, and test target from `go-makefile`.

- Run `make check` or `make build` to run all lint and verification gates and compile the provider binary.
- Run `make test` to run unit and Protocol v6 lifecycle tests.
- Run `make install-mirror` to compile the provider for the host platform and install it into `~/.terraform.d/plugins/registry.tf.infra.goodkind.io/goodkind/smtp2go/`.

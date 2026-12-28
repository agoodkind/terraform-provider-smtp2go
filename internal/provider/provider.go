// Package provider implements the smtp2go OpenTofu provider and its resources.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/agoodkind/terraform-provider-smtp2go/internal/smtp2go"
)

const smtp2goEnvironmentName = "SMTP2GO_API_KEY"

var _ provider.Provider = (*smtp2goProvider)(nil)

type smtp2goProvider struct {
	version string
}

type providerModel struct {
	APIKey types.String `tfsdk:"api_key"`
	APIURL types.String `tfsdk:"api_url"`
}

// New returns a constructor function for the smtp2go provider.
//
// Pass a semantic version string or "dev" for local builds.
//
// Example version string:
//
//	"0.1.0"
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &smtp2goProvider{version: version}
	}
}

func (p *smtp2goProvider) Metadata(
	_ context.Context,
	_ provider.MetadataRequest,
	resp *provider.MetadataResponse,
) {
	resp.TypeName = "smtp2go"
	resp.Version = p.version
}

func (p *smtp2goProvider) Schema(
	_ context.Context,
	_ provider.SchemaRequest,
	resp *provider.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages SMTP2GO SMTP users with write-only password support.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "SMTP2GO API key. " +
					"Falls back to the `SMTP2GO_API_KEY` environment variable when unset or empty.",
			},
			"api_url": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "SMTP2GO REST API base URL. " +
					"Defaults to `https://api.smtp2go.com/v3`. " +
					"HTTP is permitted only for `localhost` or a loopback IP address.",
			},
		},
	}
}

func (p *smtp2goProvider) Configure(
	ctx context.Context,
	req provider.ConfigureRequest,
	resp *provider.ConfigureResponse,
) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.APIKey.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("api_key"),
			"Unknown SMTP2GO API key",
			"Set api_key to a known value or provide the SMTP2GO_API_KEY environment variable.",
		)
	}

	if config.APIURL.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("api_url"),
			"Unknown SMTP2GO API URL",
			"Set api_url to a known value or omit it to use the default SMTP2GO endpoint.",
		)
	}

	if resp.Diagnostics.HasError() {
		return
	}

	apiKey := config.APIKey.ValueString()
	if apiKey == "" {
		apiKey = os.Getenv(smtp2goEnvironmentName)
	}

	if apiKey == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("api_key"),
			"Missing SMTP2GO API key",
			"Configure api_key in the provider block or set the SMTP2GO_API_KEY environment variable.",
		)

		return
	}

	apiURL := config.APIURL.ValueString()
	if apiURL == "" {
		apiURL = smtp2go.DefaultAPIURL
	}

	client, err := smtp2go.NewClient(apiURL, apiKey)
	if err != nil {
		resp.Diagnostics.AddAttributeError(
			path.Root("api_url"),
			"Invalid SMTP2GO provider configuration",
			err.Error(),
		)

		return
	}

	resp.ResourceData = client
	resp.DataSourceData = client
}

func (p *smtp2goProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &userResource{} },
	}
}

func (p *smtp2goProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

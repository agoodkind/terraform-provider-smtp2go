package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/agoodkind/terraform-provider-smtp2go/internal/smtp2go"
)

const (
	attrWO        = "password_wo"
	attrWOVersion = "password_wo_version"
)

var (
	_ resource.Resource                = (*userResource)(nil)
	_ resource.ResourceWithConfigure   = (*userResource)(nil)
	_ resource.ResourceWithImportState = (*userResource)(nil)

	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
)

type userResource struct {
	client *smtp2go.Client
}

type userModel struct {
	ID                types.String `tfsdk:"id"`
	Username          types.String `tfsdk:"username"`
	Description       types.String `tfsdk:"description"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	Status            types.String `tfsdk:"status"`
}

func (r *userResource) Metadata(
	_ context.Context,
	req resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(
	_ context.Context,
	_ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an SMTP2GO SMTP user. " +
			"Passwords use write-only attributes and are never stored in OpenTofu state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Resource identifier, equal to the SMTP username.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"username": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "SMTP username. Changing this value replaces the resource.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(
						usernamePattern,
						"must start with a letter or digit and contain only letters, digits, periods, underscores, @, or hyphens",
					),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				MarkdownDescription: "Optional description for the SMTP user. Defaults to an empty string.",
			},
			attrWO: schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
				MarkdownDescription: "Write-only SMTP password, omitted from plans and state. " +
					"Required when creating a user or rotating the password. Requires `password_wo_version`.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.AlsoRequires(path.MatchRoot(attrWOVersion)),
				},
			},
			attrWOVersion: schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "Version counter for `password_wo`. " +
					"Increment this value to rotate the password in SMTP2GO. Requires `password_wo`.",
				Validators: []validator.Int64{
					int64validator.AtLeast(1),
					int64validator.AlsoRequires(path.MatchRoot(attrWO)),
				},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Current SMTP2GO user status, such as `allowed`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *userResource) Configure(
	_ context.Context,
	req resource.ConfigureRequest,
	resp *resource.ConfigureResponse,
) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*smtp2go.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource configure type",
			fmt.Sprintf("Expected *smtp2go.Client, got %T.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *userResource) Create(
	ctx context.Context,
	req resource.CreateRequest,
	resp *resource.CreateResponse,
) {
	var plan userModel
	var config userModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.PasswordWO.IsNull() ||
		config.PasswordWO.IsUnknown() ||
		config.PasswordWO.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root(attrWO),
			"Missing write-only password",
			"Creating an smtp2go_user requires both password_wo and password_wo_version.",
		)

		return
	}

	username := plan.Username.ValueString()
	description := plan.Description.ValueString()

	if err := r.client.AddUser(
		ctx,
		username,
		config.PasswordWO.ValueString(),
		description,
	); err != nil {
		resp.Diagnostics.AddError("SMTP2GO user creation failed", err.Error())

		return
	}

	plan.ID = types.StringValue(username)
	plan.Status = types.StringValue(smtp2go.StatusAllowed)
	plan.PasswordWO = types.StringNull()

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Read(
	ctx context.Context,
	req resource.ReadRequest,
	resp *resource.ReadResponse,
) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	username := state.Username.ValueString()
	user, found, err := r.client.ViewUser(ctx, username)
	if err != nil {
		resp.Diagnostics.AddError("SMTP2GO user read failed", err.Error())

		return
	}

	if !found {
		resp.State.RemoveResource(ctx)

		return
	}

	state.ID = types.StringValue(user.Username)
	state.Username = types.StringValue(user.Username)
	state.Status = types.StringValue(user.Status)
	state.PasswordWO = types.StringNull()

	if user.Description != nil {
		state.Description = types.StringValue(*user.Description)
	} else if state.Description.IsNull() {
		state.Description = types.StringValue("")
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *userResource) Update(
	ctx context.Context,
	req resource.UpdateRequest,
	resp *resource.UpdateResponse,
) {
	var plan userModel
	var state userModel
	var config userModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	username := plan.Username.ValueString()
	description := plan.Description.ValueString()
	versionChanged := !plan.PasswordWOVersion.Equal(state.PasswordWOVersion)
	rotatePassword := versionChanged && !plan.PasswordWOVersion.IsNull()
	descriptionChanged := !plan.Description.Equal(state.Description)

	if rotatePassword {
		if config.PasswordWO.IsNull() ||
			config.PasswordWO.IsUnknown() ||
			config.PasswordWO.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(
				path.Root(attrWO),
				"Missing write-only password",
				"Changing password_wo_version requires a non-empty password_wo value.",
			)

			return
		}

		if err := r.client.EditUser(
			ctx,
			username,
			config.PasswordWO.ValueString(),
			description,
			smtp2go.StatusAllowed,
		); err != nil {
			resp.Diagnostics.AddError("SMTP2GO user update failed", err.Error())

			return
		}
	} else if descriptionChanged {
		if err := r.client.EditUser(ctx, username, "", description, ""); err != nil {
			resp.Diagnostics.AddError("SMTP2GO user update failed", err.Error())

			return
		}
	}

	plan.ID = types.StringValue(username)
	plan.PasswordWO = types.StringNull()
	if plan.Status.IsNull() || plan.Status.IsUnknown() {
		plan.Status = state.Status
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *userResource) Delete(
	ctx context.Context,
	req resource.DeleteRequest,
	resp *resource.DeleteResponse,
) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.client.RemoveUser(ctx, state.Username.ValueString()); err != nil {
		resp.Diagnostics.AddError("SMTP2GO user deletion failed", err.Error())
	}
}

// ImportState imports an existing SMTP2GO user by username.
//
// It sets username and id in state without resetting the password or
// requiring password_wo.
//
// Example import ID:
//
//	"host-a-relay"
func (r *userResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	if !usernamePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError(
			"Invalid SMTP2GO import ID",
			fmt.Sprintf(
				"Import ID %q must start with a letter or digit and contain only "+
					"letters, digits, periods, underscores, @, or hyphens.",
				req.ID,
			),
		)

		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("username"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

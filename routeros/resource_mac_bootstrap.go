// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package routeros

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/go-cty/cty"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/macboot"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/tlspin"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

var macBootstrapFunc = macboot.Bootstrap

var (
	macBootstrapInsecureWarning = diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  "Layer-2 MAC-Telnet bootstrap uses cleartext transport after login",
		Detail: "The login does not send the password in clear text, but all commands and their output are cleartext, and nothing proves " +
			"that the other side is the router. Run it only on a trusted, isolated segment, and turn the MAC servers off in stage 2.",
	}
	macBootstrapFingerprintWarning = diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  "TLS fingerprint learned over unauthenticated layer 2",
		Detail:   macboot.UnverifiedFingerprintWarning,
	}
)

// ResourceMacBootstrap provisions initial IPv4 and TLS REST/API access on an
// unaddressed RouterOS device over layer-2 MAC-Telnet (UDP/20561).
func ResourceMacBootstrap() *schema.Resource {
	resSchema := map[string]*schema.Schema{
		MetaId: {
			Type:     schema.TypeInt,
			Optional: true,
			ForceNew: true,
			Default:  int(Name),
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				return true
			},
		},
		MetaResourcePath: {
			Type:     schema.TypeString,
			Optional: true,
			ForceNew: true,
			Default:  localResourcePath,
			DiffSuppressFunc: func(k, old, new string, d *schema.ResourceData) bool {
				return true
			},
		},
		"interface": {
			Type:         schema.TypeString,
			Required:     true,
			ValidateFunc: validation.StringIsNotWhiteSpace,
			Description:  "Network interface of the computer that runs Terraform. It must be on the same layer-2 segment as the router.",
		},
		"mac_address": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validateParsed(macboot.NormalizeMAC),
			DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
				oldMAC, oldErr := macboot.NormalizeMAC(old)
				newMAC, newErr := macboot.NormalizeMAC(new)
				return oldErr == nil && newErr == nil && oldMAC == newMAC
			},
			Description: "MAC address of the router interface on that segment.",
		},
		"address": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validateParsed(macboot.ParseAddress),
			Description:  "IPv4 address with a prefix length to add to `target_interface`, for example `192.168.88.1/24`.",
		},
		"target_interface": {
			Type:         schema.TypeString,
			Required:     true,
			ForceNew:     true,
			ValidateFunc: validation.All(validation.StringIsNotWhiteSpace, validateParsed(macboot.QuoteRouterOSString)),
			Description:  "Router interface that gets `address`, for example `ether2` or `bridge`.",
		},
		"username": {
			Type:         schema.TypeString,
			Required:     true,
			ValidateFunc: validation.StringIsNotWhiteSpace,
			Description:  "RouterOS user for the MAC-Telnet login. Use one of the group `full`, such as the default `admin`.",
		},
		"password": {
			Type:        schema.TypeString,
			Optional:    true,
			Sensitive:   true,
			WriteOnly:   true,
			Description: "Current password of `username`. Leave it out if the password is empty. The bootstrap does not change it.",
		},
		"password_wo_version": PropWriteOnlyVersionForceNew("password"),
		"allow_insecure_l2": {
			Type:     schema.TypeBool,
			Required: true,
			Description: "Must be `true`. It confirms that the commands and the output of the MAC-Telnet session are clear text without " +
				"server authentication, and that the segment is trusted and isolated.",
		},
		"expected_tls_fingerprint": {
			Type:         schema.TypeString,
			Optional:     true,
			ValidateFunc: validateParsed(tlspin.Normalize),
			Description: "SHA-256 fingerprint of an existing certificate named `certificate_name`, obtained from the router over another " +
				"channel, for example the serial console. If the router has another certificate or none, the bootstrap stops before it " +
				"changes anything.",
		},
		"certificate_name": {
			Type:     schema.TypeString,
			Optional: true,
			ForceNew: true,
			Default:  macboot.DefaultCertificateName,
			ValidateFunc: validateParsed(func(s string) (string, error) {
				return s, macboot.CheckCertificateName(s)
			}),
			Description: "Name of the TLS certificate on the router. If there is none with this name, the router creates and signs one itself.",
		},
		"enable_api_ssl": {
			Type:        schema.TypeBool,
			Optional:    true,
			ForceNew:    true,
			Default:     false,
			Description: "Also use the certificate for the `api-ssl` service and enable it.",
		},
		"timeout": {
			Type:         schema.TypeString,
			Optional:     true,
			Default:      macboot.DefaultBootstrapTimeout.String(),
			ValidateFunc: validatePositiveDuration,
			Description:  "Time limit for the whole bootstrap, for example `90s`.",
		},
		"tls_fingerprint": {
			Type:     schema.TypeString,
			Computed: true,
			Description: "SHA-256 fingerprint of the certificate in lowercase hex. Without `expected_tls_fingerprint`, compare it with the " +
				"one on the router before you use it as `tls_fingerprint` of the provider.",
		},
		"router_address": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "`address` without the prefix length. The REST API answers there over HTTPS with the certificate above.",
		},
		"identity": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "Name of the router at the time of the bootstrap.",
		},
		"routeros_version": {
			Type:        schema.TypeString,
			Computed:    true,
			Description: "RouterOS version at the time of the bootstrap.",
		},
	}

	return &schema.Resource{
		Description: "Gives a router without an IP address an IPv4 address and a TLS certificate over layer 2 (MAC-Telnet), enables the " +
			"HTTPS REST API and checks it against the certificate. Everything else belongs in a second stage that uses this API. " +
			"Destroying the resource only removes it from the Terraform state: the address, the certificate and the services stay on the router.",
		ValidateRawResourceConfigFuncs: []schema.ValidateRawResourceConfigFunc{validateMacBootstrapConfig},
		CustomizeDiff:                  customizeMacBootstrapDiff,
		CreateContext:                  resourceMacBootstrapCreate,
		ReadContext: func(context.Context, *schema.ResourceData, interface{}) diag.Diagnostics {
			return nil
		},
		UpdateContext: resourceMacBootstrapUpdate,
		DeleteContext: func(_ context.Context, d *schema.ResourceData, _ interface{}) diag.Diagnostics {
			d.SetId("")
			return nil
		},
		Schema: resSchema,
	}
}

func validateParsed[T any](parse func(string) (T, error)) func(interface{}, string) ([]string, []error) {
	return func(v interface{}, k string) (ws []string, errs []error) {
		if _, err := parse(v.(string)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", k, err))
		}
		return
	}
}

func validatePositiveDuration(v interface{}, k string) (ws []string, errs []error) {
	if d, err := time.ParseDuration(v.(string)); err != nil || d <= 0 {
		errs = append(errs, fmt.Errorf("%q must be a positive Go duration string", k))
	}
	return
}

// validateMacBootstrapConfig shows the warnings on every plan. A CustomizeDiff cannot return warnings.
func validateMacBootstrapConfig(_ context.Context, req schema.ValidateResourceConfigFuncRequest, resp *schema.ValidateResourceConfigFuncResponse) {
	if req.RawConfig.IsNull() || !req.RawConfig.IsKnown() {
		return
	}

	allow := req.RawConfig.GetAttr("allow_insecure_l2")
	if allow.IsNull() || !allow.IsKnown() {
		return
	}
	if allow.False() {
		resp.Diagnostics = append(resp.Diagnostics, diag.Diagnostic{
			Severity:      diag.Error,
			Summary:       "Layer-2 bootstrap needs an explicit opt-in",
			Detail:        errMacBootstrapOptIn.Error(),
			AttributePath: cty.GetAttrPath("allow_insecure_l2"),
		})
		return
	}

	resp.Diagnostics = append(resp.Diagnostics, macBootstrapInsecureWarning)
	if req.RawConfig.GetAttr("expected_tls_fingerprint").IsNull() {
		resp.Diagnostics = append(resp.Diagnostics, macBootstrapFingerprintWarning)
	}
}

var errMacBootstrapOptIn = fmt.Errorf("%w. Set allow_insecure_l2 = true only on a trusted, isolated layer-2 segment", macboot.ErrInsecureL2Required)

func customizeMacBootstrapDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	if d.NewValueKnown("allow_insecure_l2") && !d.Get("allow_insecure_l2").(bool) {
		return errMacBootstrapOptIn
	}

	// A fingerprint added later must not start another bootstrap if it only confirms the known one.
	if d.Id() != "" && d.HasChange("expected_tls_fingerprint") && d.NewValueKnown("expected_tls_fingerprint") && !macBootstrapFingerprintConfirmed(d) {
		return d.ForceNew("expected_tls_fingerprint")
	}

	return nil
}

func macBootstrapFingerprintConfirmed(d interface{ Get(string) interface{} }) bool {
	expected := d.Get("expected_tls_fingerprint").(string)
	if expected == "" {
		return true
	}
	normalized, err := tlspin.Normalize(expected)
	return err == nil && normalized == d.Get("tls_fingerprint").(string)
}

func resourceMacBootstrapCreate(ctx context.Context, d *schema.ResourceData, _ interface{}) diag.Diagnostics {
	if !d.Get("allow_insecure_l2").(bool) {
		return diag.FromErr(errMacBootstrapOptIn)
	}

	timeout, err := time.ParseDuration(d.Get("timeout").(string))
	if err != nil {
		return diag.FromErr(err)
	}

	var password string
	if v, rawDiags := d.GetRawConfigAt(cty.GetAttrPath("password")); !rawDiags.HasError() && v.IsKnown() && !v.IsNull() {
		password = v.AsString()
	}

	cfg := macboot.BootstrapConfig{
		Interface:              d.Get("interface").(string),
		MACAddress:             d.Get("mac_address").(string),
		Address:                d.Get("address").(string),
		TargetInterface:        d.Get("target_interface").(string),
		Username:               d.Get("username").(string),
		Password:               password,
		AllowInsecureL2:        true,
		ExpectedTLSFingerprint: d.Get("expected_tls_fingerprint").(string),
		CertificateName:        d.Get("certificate_name").(string),
		EnableAPISSL:           d.Get("enable_api_ssl").(bool),
		Timeout:                timeout,
	}

	diags := diag.Diagnostics{macBootstrapInsecureWarning}
	if cfg.ExpectedTLSFingerprint == "" {
		diags = append(diags, macBootstrapFingerprintWarning)
	}

	res, err := macBootstrapFunc(ctx, cfg)
	if err != nil {
		return append(diags, diag.FromErr(err)...)
	}

	mac, err := macboot.NormalizeMAC(cfg.MACAddress)
	if err != nil {
		return append(diags, diag.FromErr(err)...)
	}
	d.SetId(mac + "/" + res.RouterAddress)
	for k, v := range map[string]interface{}{
		"tls_fingerprint":  res.TLSFingerprint,
		"router_address":   res.RouterAddress,
		"identity":         res.Identity,
		"routeros_version": res.RouterOSVersion,
	} {
		if err := d.Set(k, v); err != nil {
			return append(diags, diag.FromErr(err)...)
		}
	}

	return diags
}

// resourceMacBootstrapUpdate only stores the new values: later plans and applies must not need layer 2.
func resourceMacBootstrapUpdate(_ context.Context, d *schema.ResourceData, _ interface{}) diag.Diagnostics {
	if !macBootstrapFingerprintConfirmed(d) {
		// Only a value that was unknown in the plan gets here. Any other one replaces the resource.
		d.Partial(true)
		return diag.Errorf("expected_tls_fingerprint does not match the tls_fingerprint %s of the router", d.Get("tls_fingerprint"))
	}

	return nil
}

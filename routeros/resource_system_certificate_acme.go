package routeros

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/diag"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/validation"
)

const (
	certificateMenu  = "/certificate"
	acmeAddCommand   = certificateMenu + "/add-acme"
	acmeRenewCommand = certificateMenu + "/acme-renew"

	// The authority RouterOS uses without directory-url: https://letsencrypt.org/docs/acme-protocol-updates/
	letsEncryptDirectoryURL = "https://acme-v02.api.letsencrypt.org/directory"

	// acmeUnknownID starts the ID of a certificate whose real ID is not known: the command was sent, but the certificate
	// did not show up. The next read looks for it by name.
	acmeUnknownID = "name="
)

var acmePollInterval = 2 * time.Second

// acmeIssuedAttributes can change with every renewal.
var acmeIssuedAttributes = []string{
	"acme_status", "akid", "common_name", "expired", "fingerprint", "invalid_after", "invalid_before", "issuer",
	"serial_number", "skid", "subject_alt_name",
}

// https://manual.mikrotik.com/docs/authentication-authorization-accounting/certificates/ (ACME client)
// https://manual.mikrotik.com/docs/cli-reference/certificate/add-acme/
func ResourceSystemCertificateACME() *schema.Resource {
	computed := func(description string) *schema.Schema {
		return &schema.Schema{Type: schema.TypeString, Computed: true, Description: description}
	}

	eabVersion := PropWriteOnlyVersionForceNew("eab_key_b64")
	eabVersion.RequiredWith = []string{"eab_key_b64"}
	// The SDK leaves 0 in state when the argument is removed, so 0 has to mean that there is no version.
	eabVersion.ValidateFunc = validation.IntAtLeast(1)
	eabVersion.Description += " The first version is 1 or higher."

	resSchema := map[string]*schema.Schema{
		MetaResourcePath: PropResourcePath(certificateMenu),
		MetaId:           PropId(Id),

		KeyName: {
			Type:         schema.TypeString,
			Required:     true,
			ValidateFunc: validation.StringIsNotEmpty,
			Description:  "Name of the certificate on the router. It can be changed without a new certificate.",
		},
		"domain_names": {
			Type:     schema.TypeSet,
			Required: true,
			ForceNew: true,
			MinItems: 1,
			Elem:     &schema.Schema{Type: schema.TypeString, ValidateFunc: validateACMEDomain},
			Description: "Domain names of the certificate, or a wildcard domain. The authority has to be able to " +
				"validate every name. Use lower case.",
		},
		"directory_url": {
			Type:         schema.TypeString,
			Optional:     true,
			ForceNew:     true,
			ValidateFunc: validation.IsURLWithHTTPorHTTPS,
			Description:  "Directory URL of the ACME authority. Without it, RouterOS uses Let's Encrypt.",
			// An import reads the URL of the default from the router.
			DiffSuppressFunc: func(_, old, new string, _ *schema.ResourceData) bool {
				return old == letsEncryptDirectoryURL && new == "" || old == "" && new == letsEncryptDirectoryURL
			},
		},
		"eab_kid": {
			Type:         schema.TypeString,
			Optional:     true,
			ForceNew:     true,
			RequiredWith: []string{"eab_key_b64"},
			ValidateFunc: validation.StringIsNotEmpty,
			Description:  "Key identifier for external account binding (EAB), if the authority requires it.",
		},
		"eab_key_b64": {
			Type:         schema.TypeString,
			Optional:     true,
			Sensitive:    true,
			WriteOnly:    true,
			RequiredWith: []string{"eab_kid"},
			ValidateFunc: validation.StringIsNotEmpty,
			Description: "HMAC key for external account binding (EAB), base64url encoded. This is a write-only attribute " +
				"(not stored in plan or state); increment `eab_key_b64_wo_version` to request a new certificate with a " +
				"new key.",
		},
		"eab_key_b64_wo_version": eabVersion,
		"renewal_trigger": {
			Type:     schema.TypeString,
			Optional: true,
			Description: "Any text. A change to another text runs `/certificate/acme-renew` and waits for the new " +
				"certificate. The value has no effect when the certificate is created, or when the argument is removed.",
		},

		"acme_status": computed("State of the ACME client on the router. For an issued certificate, the time of the next " +
			"renewal."),
		"akid":        computed("Authority key identifier."),
		"common_name": computed("Common name of the certificate."),
		"expired": {
			Type:        schema.TypeBool,
			Computed:    true,
			Description: "Whether the certificate is expired.",
		},
		"fingerprint":      computed("SHA-256 fingerprint of the certificate. It changes with every renewal."),
		"invalid_after":    computed("End of the validity time. It changes with every renewal."),
		"invalid_before":   computed("Start of the validity time."),
		"issuer":           computed("Subject of the authority that issued the certificate."),
		"revoked":          computed("Time when the certificate was revoked. The next apply replaces a revoked certificate."),
		"serial_number":    computed("Serial number of the certificate."),
		"skid":             computed("Subject key identifier."),
		"subject_alt_name": computed("Subject alternative names of the certificate."),
	}

	return &schema.Resource{
		Description: "Gets a certificate from an ACME authority, such as Let's Encrypt (`/certificate/add-acme`), and waits " +
			"until it is issued.",

		CreateContext: acmeCreate,
		ReadContext:   acmeRead,
		UpdateContext: acmeUpdate,
		DeleteContext: acmeDelete,

		Importer: &schema.ResourceImporter{
			StateContext: ImportStateCustomContext(resSchema),
		},

		CustomizeDiff: acmeCustomizeDiff,

		Schema: resSchema,

		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(10 * time.Minute),
			Update: schema.DefaultTimeout(10 * time.Minute),
		},
	}
}

func acmeCustomizeDiff(_ context.Context, d *schema.ResourceDiff, _ interface{}) error {
	if d.Id() == "" {
		return nil
	}

	if d.Get("revoked").(string) != "" {
		if err := d.SetNewComputed("revoked"); err != nil {
			return err
		}
		return d.ForceNew("revoked")
	}

	renew := d.HasChange("renewal_trigger") && d.Get("renewal_trigger").(string) != ""
	if !renew && d.NewValueKnown("renewal_trigger") {
		return nil
	}
	// What depends on the certificate has to be planned with the values after the renewal.
	for _, name := range acmeIssuedAttributes {
		if err := d.SetNewComputed(name); err != nil {
			return err
		}
	}

	return nil
}

func validateACMEDomain(i interface{}, k string) (warnings []string, errors []error) {
	if v, ok := i.(string); !ok || v == "" || strings.ContainsAny(v, ", \t\r\n") {
		return nil, []error{fmt.Errorf("%s: expected one domain name without spaces and commas, got %q", k, i)}
	}
	// The case has no meaning in a domain name, but in the set it would be another name and replace the certificate.
	if v := i.(string); v != strings.ToLower(v) {
		return nil, []error{fmt.Errorf("%s: expected a domain name in lower case, got %q", k, i)}
	}

	return nil, nil
}

func acmeCreate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	client, diags := acmeClient(m)
	if diags.HasError() {
		return diags
	}
	name := d.Get(KeyName).(string)

	existing, err := acmeLookup(client, "name", name)
	if err != nil {
		return acmeError("Failed to read the certificates", fmt.Sprintf("%s did not run: %s", acmeAddCommand, err))
	}
	if existing != nil {
		return acmeError("The certificate already exists", fmt.Sprintf("The router already has a certificate %q with the ID "+
			"%s. Import it if this resource should manage it. Otherwise remove it or choose another name.", name, existing[".id"]))
	}

	var domains []string
	for _, domain := range d.Get("domain_names").(*schema.Set).List() {
		// The plan checks only the names that are known. The IP Cloud name can be empty at first.
		if _, errs := validateACMEDomain(domain, "domain_names"); len(errs) > 0 {
			return acmeError("Invalid domain name", fmt.Sprintf("%s did not run: %s", acmeAddCommand, errs[0]))
		}
		domains = append(domains, domain.(string))
	}
	slices.Sort(domains)
	args := MikrotikItem{"name": name, "domain-names": strings.Join(domains, ",")}
	if directory := d.Get("directory_url").(string); directory != "" {
		args["directory-url"] = directory
	}
	if kid := d.Get("eab_kid").(string); kid != "" {
		hmac := rawConfigAttr(d.GetRawConfig(), "eab_key_b64")
		if hmac.IsNull() || !hmac.IsKnown() || hmac.AsString() == "" {
			return acmeError("The EAB key is missing", acmeAddCommand+" did not run: eab_kid is set, but eab_key_b64 has no value.")
		}
		args["eab-kid"], args["eab-key-b64"] = kid, hmac.AsString()
		// The router could repeat it in the certificate, and the log has the replies to the lookups.
		ctx = tflog.MaskMessageStrings(ctx, hmac.AsString())
	}
	// The router can repeat an argument in its reply.
	hide := func(text string) string {
		if args["eab-key-b64"] == "" {
			return text
		}
		return strings.ReplaceAll(text, args["eab-key-b64"], "(sensitive value)")
	}

	_, cmdErr := runCommand(ctx, client, acmeAddCommand, args)
	if cmdErr != nil && commandStateOf(cmdErr) == commandNotSent {
		return acmeError("The command was not sent", fmt.Sprintf("%s did not run: %s", acmeAddCommand, hide(commandCause(cmdErr))))
	}

	// From here on the router can have the certificate. With an ID, Terraform keeps a failed create in the state as
	// tainted, and the next apply removes the certificate before it requests another one.
	d.SetId(acmeUnknownID + name)

	if cmdErr != nil && commandStateOf(cmdErr) != commandUnknown {
		left, err := acmePoll(ctx, client, func(c Client) (MikrotikItem, error) { return acmeLookup(c, "name", name) })
		switch {
		case err != nil: // the next apply looks again
		case acmeManaged(left) && !acmeIssued(left) && maps.Equal(acmeDomains(left), acmeDomains(args)):
			d.SetId(left[".id"])
		default:
			// Nothing is left, or somebody else took the name after the check above. That certificate must stay.
			d.SetId("")
		}
		return acmeError("RouterOS did not issue the certificate", fmt.Sprintf("%s failed: %s", acmeAddCommand, hide(commandCause(cmdErr))))
	}
	if cmdErr != nil {
		client.dropConnections()
	}

	// The certificate itself tells the result, even if the reply was lost. The command is not sent again.
	item, err := acmeWait(ctx, func(ctx context.Context) (MikrotikItem, error) {
		return acmePoll(ctx, client, func(c Client) (MikrotikItem, error) { return acmeLookup(c, "name", name) })
	}, acmeIssued, "")
	if item != nil {
		d.SetId(item[".id"])
	}
	if err != nil {
		detail := err.Error()
		if cmdErr != nil && item == nil {
			detail += fmt.Sprintf(" The router did not report the result of %s: %s.", acmeAddCommand, commandCause(cmdErr))
		}
		return acmeError("The certificate was not issued", hide(fmt.Sprintf("Certificate %q: %s\n\nThe resource is tainted: "+
			"the next apply removes what is left of the request from the router and requests the certificate again.",
			name, detail)))
	}

	return acmeToState(item, d)
}

func acmeRead(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	client, diags := acmeClient(m)
	if diags.HasError() {
		return diags
	}

	item, err := acmeFind(client, d)
	if err != nil {
		return diag.FromErr(err)
	}
	if item == nil {
		d.SetId("")
		return nil
	}

	return acmeToState(item, d)
}

func acmeUpdate(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	client, diags := acmeClient(m)
	if diags.HasError() {
		return diags
	}

	if d.HasChange(KeyName) {
		const command = certificateMenu + "/set"
		if _, err := runCommand(ctx, client, command, MikrotikItem{".id": d.Id(), "name": d.Get(KeyName).(string)}); err != nil {
			d.Partial(true)
			return acmeError("Failed to rename the certificate", fmt.Sprintf("%s: %s", command, commandCause(err)))
		}
	}

	if d.HasChange("renewal_trigger") && d.Get("renewal_trigger").(string) != "" {
		if diags := acmeRenew(ctx, d, client); diags.HasError() {
			// State keeps the old trigger, so that the next plan renews the certificate.
			d.Partial(true)
			return diags
		}
	}

	return acmeRead(ctx, d, m)
}

func acmeRenew(ctx context.Context, d *schema.ResourceData, client contextClient) diag.Diagnostics {
	before, err := acmeFind(client, d)
	if err != nil {
		return acmeError("Failed to read the certificate", fmt.Sprintf("%s did not run: %s", acmeRenewCommand, err))
	}
	if before == nil {
		return acmeError("The certificate no longer exists", acmeRenewCommand+" did not run.")
	}

	// "numbers" is the name of the console's unnamed argument:
	// https://manual.mikrotik.com/docs/developer-guides/rest-api/
	_, cmdErr := runCommand(ctx, client, acmeRenewCommand, MikrotikItem{"numbers": before[".id"]})
	if cmdErr != nil && commandStateOf(cmdErr) != commandUnknown {
		return acmeError("The certificate was not renewed", fmt.Sprintf("%s failed: %s", acmeRenewCommand, commandCause(cmdErr)))
	}
	if cmdErr != nil {
		client.dropConnections()
	}

	_, err = acmeWait(ctx, func(ctx context.Context) (MikrotikItem, error) {
		return acmePoll(ctx, client, func(c Client) (MikrotikItem, error) { return acmeFind(c, d) })
	}, func(item MikrotikItem) bool {
		return acmeIssued(item) && item["fingerprint"] != before["fingerprint"]
	}, acmeFailure(before))
	if err != nil {
		detail := fmt.Sprintf("Certificate %q: %s", before["name"], err)
		if ctx.Err() != nil {
			detail += "\n\nThe renewal can still finish. If the fingerprint is new after a refresh, set renewal_trigger back to " +
				"its old value. Otherwise the next apply requests another renewal."
		}
		return acmeError("The certificate was not renewed", detail)
	}

	return nil
}

func acmeDelete(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	client, diags := acmeClient(m)
	if diags.HasError() {
		return diags
	}

	item, err := acmeFind(client, d)
	if err != nil {
		return diag.FromErr(err)
	}
	if item == nil {
		// We inform the user that the resource no longer exists.
		d.SetId("")
		return diag.Diagnostics{{Severity: diag.Warning, Summary: errorNoLongerExists.Error()}}
	}

	const command = certificateMenu + "/remove"
	if _, err := runCommand(ctx, client, command, MikrotikItem{"numbers": item[".id"]}); err != nil {
		return acmeError("Failed to remove the certificate", fmt.Sprintf("%s: %s", command, commandCause(err)))
	}

	d.SetId("")
	return nil
}

func acmeClient(m interface{}) (contextClient, diag.Diagnostics) {
	client, ok := m.(contextClient)
	if !ok {
		// The client of a provider without a connection. Its error names the setting that is missing.
		if refusing, ok := m.(Client); ok {
			if err := refusing.SendRequest(crudRead, &URL{Path: certificateMenu}, nil, &[]MikrotikItem{}); err != nil {
				return nil, diag.FromErr(err)
			}
		}
		return nil, acmeError("Unexpected client", fmt.Sprintf("Got %T.", m))
	}

	return client, nil
}

func acmeError(summary, detail string) diag.Diagnostics {
	return diag.Diagnostics{{Severity: diag.Error, Summary: summary, Detail: detail}}
}

// acmePoll limits one lookup after a command: the router may not answer, and the lookup is made again. Other lookups have
// the timeout of the provider.
func acmePoll(ctx context.Context, client contextClient, lookup func(Client) (MikrotikItem, error)) (MikrotikItem, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()

	return lookup(client.withContext(ctx))
}

// acmeLookup returns nil if there is no such certificate.
func acmeLookup(client Client, property, value string) (MikrotikItem, error) {
	rows, err := ReadItemsFilteredWithProplist([]string{property + "=" + value}, nil, certificateMenu, client)
	if err != nil || len(*rows) == 0 {
		return nil, err
	}

	return (*rows)[0], nil
}

// acmeFind looks the certificate up by ID, and then by name: the real ID may be unknown, or somebody may have requested
// the certificate again on the router. A certificate with this name from another source does not count.
func acmeFind(client Client, d *schema.ResourceData) (MikrotikItem, error) {
	if !strings.HasPrefix(d.Id(), acmeUnknownID) {
		if item, err := acmeLookup(client, Id.String(), d.Id()); err != nil || item != nil {
			return item, err
		}
	}

	name := d.Get(KeyName).(string)
	if name == "" {
		return nil, nil // an import
	}
	item, err := acmeLookup(client, "name", name)
	if err != nil || !acmeManaged(item) {
		return nil, err
	}

	return item, nil
}

func acmeManaged(item MikrotikItem) bool {
	return BoolFromMikrotikJSON(item["acme-managed"]) || item["acme-status"] != "" || item["domain-names"] != ""
}

func acmeDomains(item MikrotikItem) map[string]bool {
	domains := map[string]bool{}
	for domain := range strings.SplitSeq(item["domain-names"], ",") {
		if domain = strings.ToLower(strings.TrimSpace(domain)); domain != "" {
			domains[domain] = true
		}
	}

	return domains
}

func acmeRevoked(item MikrotikItem) string {
	if value := item["revoked"]; value != "false" && value != "no" {
		return value
	}

	return ""
}

// acmeIssued tells whether a service can use the certificate.
func acmeIssued(item MikrotikItem) bool {
	return item["fingerprint"] != "" && item["invalid-after"] != "" && acmeRevoked(item) == "" &&
		!BoolFromMikrotikJSON(item["expired"])
}

// acmeFailure returns the error of the last request. RouterOS keeps the certificate with the error as its comment, for
// example "http-01 challenge validation failed". Another text may tell the progress, so it does not count.
func acmeFailure(item MikrotikItem) string {
	for _, name := range []string{"comment", "acme-status"} {
		if text := strings.ToLower(item[name]); strings.Contains(text, "fail") || strings.Contains(text, "error") {
			return item[name]
		}
	}

	return ""
}

// acmeWait looks the certificate up until it is done, until the router reports a failure other than the known one, or
// until ctx ends. With an error, it returns the certificate too if the router has it.
func acmeWait(ctx context.Context, lookup func(context.Context) (MikrotikItem, error), done func(MikrotikItem) bool, known string) (MikrotikItem, error) {
	var last MikrotikItem
	var lastErr error
	check := func(ctx context.Context) (bool, error) {
		item, err := lookup(ctx)
		if err != nil {
			lastErr = err // the router can be back before the time is over
			return false, nil
		}
		last, lastErr = item, nil
		if item == nil {
			return false, nil
		}
		if reason := acmeFailure(item); !done(item) && reason != "" && reason != known {
			return false, fmt.Errorf("the router reports: %s", reason)
		}
		return done(item), nil
	}

	err := waitUntil(ctx, acmePollInterval, func() (bool, error) { return check(ctx) })
	if err == nil || ctx.Err() == nil {
		return last, err
	}

	// The end of the time may have cut off the last lookup, or the command took all of it.
	if ok, err := check(context.WithoutCancel(ctx)); ok || err != nil {
		return last, err
	}

	text := "the time is over, see the timeouts block."
	if errors.Is(ctx.Err(), context.Canceled) {
		text = "the operation was cancelled."
	}
	switch {
	case last != nil:
		text += fmt.Sprintf(" The router shows acme-status %q, comment %q, fingerprint %q, invalid-after %q, expired %q.",
			last["acme-status"], last["comment"], last["fingerprint"], last["invalid-after"], last["expired"])
	case lastErr != nil:
		text += fmt.Sprintf(" The last lookup of the certificate failed: %s.", lastErr)
	default:
		text += " The router has no such certificate."
	}

	return last, errors.New(text + " The log of the router may tell more, see the topic acme-client.")
}

func acmeToState(item MikrotikItem, d *schema.ResourceData) diag.Diagnostics {
	configured := map[string]bool{}
	for _, domain := range d.Get("domain_names").(*schema.Set).List() {
		configured[strings.ToLower(domain.(string))] = true
	}
	imported := len(configured) == 0
	if imported && (!acmeManaged(item) || item["fingerprint"] == "") {
		return acmeError("Not an ACME certificate", fmt.Sprintf("%q cannot be imported: the ACME client of the router does "+
			"not manage it, or it is not issued.", item["name"]))
	}

	values := map[string]any{KeyName: item["name"], "revoked": acmeRevoked(item)}
	for _, name := range acmeIssuedAttributes {
		values[name] = item[SnakeToKebab(name)]
	}
	values["expired"] = BoolFromMikrotikJSON(item["expired"])

	// RouterOS cannot change these two, so they differ from the state only in another certificate.
	if imported || item[".id"] != d.Id() {
		reported := acmeDomains(item)
		if len(reported) > 0 && !maps.Equal(reported, configured) {
			values["domain_names"] = slices.Sorted(maps.Keys(reported))
		}
		if directory := item["directory-url"]; directory != "" && (imported || d.Get("directory_url").(string) != "") {
			values["directory_url"] = directory
		}
	}

	d.SetId(item[".id"])
	for name, value := range values {
		if err := d.Set(name, value); err != nil {
			return diag.FromErr(err)
		}
	}

	return nil
}

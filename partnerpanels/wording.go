package partnerpanels

import "github.com/golaravel/gofilament/pkg/filament"

// wording names the list columns a partner's panel works out, such as "Not
// used for 9 days.", so that they are shown in the reader's language. Columns
// with names and notes of people stay out of it.
func wording(p *filament.Panel) {
	for slug, columns := range map[string][]string{
		HealthSlug:             {"why"},
		CustomerOnboardingSlug: {"why", "next"},
		ResellerOnboardingSlug: {"why", "next"},
		ResellerResultsSlug:    {"why", "target", "target_state", "training"},
		ResellerRewardsSlug:    {"goal", "reached", "to_text"},
		MyRewardsSlug:          {"goal", "so_far", "mine"},
		ResellerNewsSlug:       {"to_text"},
		LeadClaimsSlug:         {"why"},
		RegisteredLeadsSlug:    {"why"},
		LeadsSlug:              {"why"},
		ResellerLeadsSlug:      {"why"},
		TeamSlug:               {"access", "training"},
		"training":             {"title", "next", "time"},
		"day-plan":             {"when", "again", "what"},
		"leave":                {"count", "left"},
		"my-leave":             {"count", "left"},
		"team-goals":           {"month", "pays", "payslip"},
		"my-goal":              {"month", "pays", "payslip"},
		"devices":              {"kind", "warranty"},
		"device-models":        {"Kind"},
		"tax-papers":           {"for", "tax", "help"},
		"accountant-files":     {"name"},
		"salary-contributions": {"name"},
		"salary-papers":        {"name", "for"},
		"gratuity":             {"pay", "by", "how"},
		"salaries":             {"salary"},
		"salary-advances":      {"monthly"},
		"payslips":             {"problem"},
	} {
		for _, c := range columns {
			p.WordKeys(slug + "." + c)
		}
	}
}

package core

// RecipeInput is one input a recipe needs.
type RecipeInput struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

// RecipeOutput is one field a recipe can fill.
type RecipeOutput struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Recipe is one kind of enrichment: what it needs, what it returns, and the default waterfall.
type Recipe struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	Description      string         `json:"description"`
	Inputs           []RecipeInput  `json:"inputs"`
	Outputs          []RecipeOutput `json:"outputs"`
	DefaultProviders []string       `json:"defaultProviders"`
	MinConfidence    float64        `json:"minConfidence"`
}

// RecipeList is every recipe, in the order the app shows them.
var RecipeList = []Recipe{
	{ID: "work_email", Label: "Find work email", Description: "Finds a person's work email from their name and company domain.",
		Inputs:  []RecipeInput{{"first_name", "First name", true}, {"last_name", "Last name", true}, {"domain", "Company domain", true}},
		Outputs: []RecipeOutput{{"email", "Email"}, {"email_status", "Email status"}},
		// Pattern guessing is free but a guess, so it goes last as the fallback.
		DefaultProviders: []string{"hunter", "apollo", "prospeo", "findymail", "leadmagic", "enrow", "dropcontact", "lusha", "pdl", "pattern"}, MinConfidence: 50},
	{ID: "person_profile", Label: "Enrich person", Description: "Job title, LinkedIn URL and email for a person at a company.",
		Inputs:           []RecipeInput{{"first_name", "First name", true}, {"last_name", "Last name", true}, {"domain", "Company domain", true}, {"linkedin_url", "LinkedIn URL", false}},
		Outputs:          []RecipeOutput{{"title", "Job title"}, {"linkedin_url", "LinkedIn URL"}, {"email", "Email"}, {"company_name", "Company name"}},
		DefaultProviders: []string{"apollo", "pdl", "dropcontact"}},
	{ID: "company_profile", Label: "Enrich company", Description: "Name, description, socials, size, revenue and funding for a company domain.",
		Inputs: []RecipeInput{{"domain", "Company domain", true}},
		Outputs: []RecipeOutput{{"name", "Company name"}, {"description", "Description"}, {"linkedin_url", "LinkedIn URL"}, {"twitter_url", "X / Twitter URL"},
			{"contact_email", "Contact email"}, {"industry", "Industry"}, {"employee_count", "Employee count"}, {"revenue", "Annual revenue"},
			{"founded_year", "Founded"}, {"location", "Headquarters"}, {"total_funding", "Total funding"},
			{"latest_funding_stage", "Latest funding round"}, {"latest_funding_date", "Latest funding date"}},
		DefaultProviders: []string{"website", "apollo", "pdl"}},
	{ID: "verify_email", Label: "Verify email", Description: "Checks whether an email address can receive mail.",
		Inputs: []RecipeInput{{"email", "Email", true}}, Outputs: []RecipeOutput{{"status", "Status"}, {"score", "Score"}},
		DefaultProviders: []string{"mx", "zerobounce", "neverbounce", "bouncer", "kickbox", "leadmagic", "hunter", "findymail", "dropcontact"}, MinConfidence: 50},
	{ID: "phone_number", Label: "Find phone number", Description: "Finds a person's mobile or direct number from their LinkedIn profile.",
		Inputs: []RecipeInput{{"linkedin_url", "LinkedIn URL", true}}, Outputs: []RecipeOutput{{"phone", "Phone"}, {"phone_type", "Line type"}},
		// Findymail and Prospeo are strongest in the US; Lusha and Dropcontact cover Europe.
		DefaultProviders: []string{"findymail", "prospeo", "leadmagic", "lusha", "rocketreach", "datagma", "dropcontact"}},
	{ID: "tech_stack", Label: "Detect tech stack", Description: "The tools a company's website uses: analytics, CRM, chat, payments, hosting.",
		Inputs: []RecipeInput{{"domain", "Company domain", true}}, Outputs: []RecipeOutput{{"technologies", "Technologies"}},
		// The one paid-first waterfall: BuiltWith sees the whole site, the free scan only the homepage.
		DefaultProviders: []string{"builtwith", "website", "apollo"}},
	{ID: "hashed_email", Label: "Person from hashed email", Description: "Who is behind an MD5 or SHA-256 email hash (from an ad platform, a CDP or a site pixel): name, title, company and work email.",
		Inputs: []RecipeInput{{"email_hash", "Email hash", true}},
		Outputs: []RecipeOutput{{"first_name", "First name"}, {"last_name", "Last name"}, {"email", "Work email"}, {"title", "Job title"},
			{"company_name", "Company name"}, {"company_domain", "Company domain"}, {"linkedin_url", "LinkedIn URL"}},
		DefaultProviders: []string{"pdl", "apollo"}},
	{ID: "uk_company", Label: "UK company record", Description: "A UK company's entry in the Companies House register: company number, registered name, status, incorporation date, SIC codes, registered address and directors.",
		Inputs: []RecipeInput{{"company_name", "Company name", true}, {"company_number", "Company number", false}},
		Outputs: []RecipeOutput{{"company_number", "Company number"}, {"legal_name", "Registered name"}, {"status", "Status"}, {"incorporated_on", "Incorporated"},
			{"company_type", "Company type"}, {"sic_codes", "SIC codes"}, {"registered_address", "Registered address"}, {"directors", "Directors"}},
		DefaultProviders: []string{"companieshouse"}},
}

// Recipes is RecipeList by id.
var Recipes = func() map[string]Recipe {
	m := map[string]Recipe{}
	for _, r := range RecipeList {
		m[r.ID] = r
	}
	return m
}()

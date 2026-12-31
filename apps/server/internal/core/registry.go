package core

// ProviderList is every built-in provider, in the order Settings shows them.
var ProviderList = []Provider{
	websiteProvider{}, patternProvider{}, mxProvider{}, hunterProvider{}, apolloProvider{}, prospeoProvider{},
	findymailProvider{}, leadmagicProvider{}, dropcontactProvider{}, lushaProvider{}, pdlProvider{}, builtwithProvider{}, zerobounceProvider{}, neverbounceProvider{}, bouncerProvider{}, kickboxProvider{}, enrowProvider{}, rocketreachProvider{}, datagmaProvider{}, companiesHouseProvider{},
}

// Providers is ProviderList by id.
var Providers = func() map[string]Provider {
	m := map[string]Provider{}
	for _, p := range ProviderList {
		m[p.Info().ID] = p
	}
	return m
}()

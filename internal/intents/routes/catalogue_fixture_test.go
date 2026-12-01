package routes

import "testing"

// Repository tests retain static identity configuration, never an archived
// runtime price catalogue. These conspicuously fake display fields make an
// accidental captured API replacement fail before it can become test evidence.
func TestCatalogueFixtureContainsOnlySyntheticDisplayMetadata(t *testing.T) {
	catalogue := catalogueFixture(t)
	if len(catalogue) != len(bindings())+2 {
		t.Fatal("synthetic fixture must contain configured identities plus two negative NEAR siblings", len(catalogue))
	}
	for _, token := range catalogue {
		if token.Price.String() != "1" || token.PriceUpdatedAt != "2000-01-01T00:00:00Z" || token.CoinGeckoID != "" {
			t.Fatal("synthetic fixture contains runtime display metadata", token.AssetID)
		}
	}
}

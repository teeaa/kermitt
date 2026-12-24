package ui

import "testing"

func TestClassifyEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   environment
		badge string
	}{
		{"gke_acme_europe-west1_prod", envProduction, "PROD"},
		{"arn:aws:eks:eu-west-1:1234:cluster/PRD-core", envProduction, "PROD"},
		{"shop-live", envProduction, "LIVE"},
		{"acme-staging", envStaging, "STAGE"},
		{"qa-cluster", envStaging, "QA"},
		{"non-prod", envStaging, "STAGE"},
		{"acme-non-prod-eu", envStaging, "STAGE"},
		{"acmeNonProd", envStaging, "STAGE"},
		{"nonprod2", envStaging, "STAGE"},
		{"pre-prod", envStaging, "STAGE"},
		{"preprod", envStaging, "STAGE"},
		{"shop-pre", envStaging, "STAGE"},
		{"uat", envStaging, "STAGE"},
		{"nonprod-dev", envDev, "DEV"},
		{"prod-non-pci", envProduction, "PROD"},
		{"minikube", envLocal, "LOCAL"},
		{"kind-kind", envLocal, "LOCAL"},
		{"team-dev", envDev, "DEV"},
		{"prod2-eu", envProduction, "PROD"},
		{"acmeProd", envProduction, "PROD"},
		{"dev01", envDev, "DEV"},
		{"k3d-demo", envLocal, "LOCAL"},
		{"prod-latest", envProduction, "PROD"},
		{"acme-eu-1", envUnknown, ""},
		{"delivery-eu", envUnknown, ""},
		{"", envUnknown, ""},
	} {
		if env, badge := classifyEnvironment(tc.name); env != tc.env || badge != tc.badge {
			t.Errorf("classifyEnvironment(%q) = %q, %q, want %q, %q", tc.name, env, badge, tc.env, tc.badge)
		}
	}
	for _, name := range []string{"prod-test", "staging-main", "dev-prod-copy"} {
		if env, _ := classifyEnvironment(name); env == envProduction {
			t.Errorf("%q is taken for production", name)
		}
	}
}

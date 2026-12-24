package ui

import (
	"regexp"
	"strings"
)

type environment string

const (
	envProduction environment = "production"
	envStaging    environment = "staging"
	envDev        environment = "dev"
	envLocal      environment = "local"
	envUnknown    environment = ""
)

// words matches whole words only, so "latest" is not "test" and "delivery" is not "live".
// Anything but a letter ends a word, so "prod2" and "eu_prod" still match.
func words(alternatives string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^a-z])(?:` + alternatives + `)(?:[^a-z]|$)`)
}

const notProd = `(?:non|pre)[-_. ]?(?:prod|production|prd|live)` // "non" alone is not enough: "prod-non-pci"

var (
	prodRe      = words("prod|production|live|main|prd")
	qualifierRe = words("test|testing|qa|uat|dev|development|staging|stage|local|localhost|mock|sandbox|demo|" + notProd)
	stagingRe   = words("staging|stage|qa|uat|pre|preprod|preproduction")
	notProdRe   = words(notProd)
	localRe     = words("local|localhost|kind|minikube|k3d|docker-desktop")
	devRe       = words("dev|development|test|testing")
	liveRe      = words("live")
	qaRe        = words("qa")
	camelRe     = regexp.MustCompile(`([a-z])([A-Z])`)
)

// classifyEnvironment guesses from a context's name what kind of cluster it is, and the label of its badge.
func classifyEnvironment(context string) (environment, string) {
	name := strings.ToLower(camelRe.ReplaceAllString(strings.TrimSpace(context), "$1-$2")) // "acmeProd" -> "acme-prod"
	if prodRe.MatchString(name) && !qualifierRe.MatchString(name) {
		if liveRe.MatchString(name) {
			return envProduction, "LIVE"
		}
		return envProduction, "PROD"
	}
	local, dev := localRe.MatchString(name), devRe.MatchString(name)
	// "nonprod" only says what it is not, so in "nonprod-dev" the other word decides
	if stagingRe.MatchString(name) || notProdRe.MatchString(name) && !local && !dev {
		if qaRe.MatchString(name) {
			return envStaging, "QA"
		}
		return envStaging, "STAGE"
	}
	if local {
		return envLocal, "LOCAL"
	}
	if dev {
		return envDev, "DEV"
	}
	return envUnknown, ""
}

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

const (
	environmentsKey  = "kermitt:context-environments" // by context; those that are not in it are guessed
	typeToDeleteKey  = "kermitt:type-name-to-delete-in-production"
	guessEnvironment = "auto"
)

// environment is the kind of cluster that a context is for, and the label of its badge: what the user chose,
// or else what its name suggests.
func (p *prefs) environment(context string) (environment, string) {
	switch chosen := p.chosenEnvironment(context); chosen {
	case guessEnvironment:
		return classifyEnvironment(context)
	case envProduction:
		return chosen, "PROD"
	case envStaging:
		return chosen, "STAGE"
	case envDev:
		return chosen, "DEV"
	case envLocal:
		return chosen, "LOCAL"
	}
	return envUnknown, ""
}

func (p *prefs) chosenEnvironment(context string) environment {
	all := cached(p, environmentsKey, func() map[string]environment { return loadJSON(p, environmentsKey, map[string]environment{}) })
	if env, ok := all[context]; ok {
		return env
	}
	return guessEnvironment
}

func (p *prefs) setEnvironment(context string, env environment) {
	all := loadJSON(p, environmentsKey, map[string]environment{})
	if env == guessEnvironment {
		delete(all, context)
	} else {
		all[context] = env
	}
	p.setJSON(environmentsKey, all)
}

func (p *prefs) typeToDelete() bool { return p.choice(typeToDeleteKey, "false", "true") == "true" }

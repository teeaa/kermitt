package ui

import (
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
)

// pin is a shortcut in the sidebar to the pods of one workload.
type pin struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Emoji      string `json:"emoji"`
	Color      string `json:"color"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"`
	PodPattern string `json:"podPattern,omitempty"`
}

type pinColor struct {
	id, name string
	rgb      uint32
}

var pinColors = []pinColor{
	{"emerald", "Emerald", 0x10b981}, {"sky", "Sky", 0x0ea5e9}, {"rose", "Rose", 0xf43f5e}, {"amber", "Amber", 0xf59e0b},
	{"purple", "Purple", 0xa855f7}, {"indigo", "Indigo", 0x6366f1}, {"fuchsia", "Fuchsia", 0xd946ef}, {"slate", "Slate", 0x64748b},
}

func (p pin) rgb() uint32 {
	for _, c := range pinColors {
		if c.id == p.Color {
			return c.rgb
		}
	}
	return pinColors[0].rgb
}

const pinsKey = "kermitt:pinned-items"

// podSuffixes are what controllers add to a workload's name: a deployment's hashes, a job's, an ordinal.
var podSuffixes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^(.+)-[0-9a-f]{5,10}-[0-9a-z]{5}$`),
	regexp.MustCompile(`(?i)^(.+)-[0-9a-z]{5}$`),
	regexp.MustCompile(`^(.+)-\d+$`),
}

// podPattern matches all pods of the workload that a pod belongs to.
func podPattern(podName string) string {
	if podName == "" {
		return "*"
	}
	for _, re := range podSuffixes {
		if m := re.FindStringSubmatch(podName); m != nil {
			return m[1] + "-*"
		}
	}
	return podName + "-*"
}

func pinLabel(pattern string) string {
	words := strings.Split(strings.TrimSuffix(pattern, "-*"), "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func (p *prefs) pins() []pin { return loadJSON[[]pin](p, pinsKey, nil) }

// savePin adds a pin without an ID, and otherwise replaces the one that has it.
func (p *prefs) savePin(v pin) {
	all := p.pins()
	if i := slices.IndexFunc(all, func(o pin) bool { return o.ID == v.ID }); v.ID != "" && i >= 0 {
		all[i] = v
	} else {
		v.ID = newID("pin")
		all = append([]pin{v}, all...)
	}
	p.setJSON(pinsKey, all)
}

func (p *prefs) deletePin(id string) {
	p.setJSON(pinsKey, slices.DeleteFunc(p.pins(), func(o pin) bool { return o.ID == id }))
}

// pinFor finds the pin of a pod's workload. Whole names are compared, as "web" is not "web-api".
func (p *prefs) pinFor(context, namespace, podName string) (pin, bool) {
	pattern := podPattern(podName)
	for _, v := range p.pins() {
		if v.Context == context && v.Namespace == namespace && v.PodPattern == pattern {
			return v, true
		}
	}
	return pin{}, false
}

func (p *prefs) togglePin(context, namespace, podName string) {
	if v, ok := p.pinFor(context, namespace, podName); ok {
		p.deletePin(v.ID)
		return
	}
	pattern := podPattern(podName)
	p.savePin(pin{
		Label: pinLabel(pattern), Emoji: "📦", Color: pinColors[rand.IntN(len(pinColors))].id,
		Context: context, Namespace: namespace, PodPattern: pattern,
	})
}

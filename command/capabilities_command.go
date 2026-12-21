package command

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/console"
)

// capabilitiesSchemaVersion is the version of the capabilities JSON
// contract.
const capabilitiesSchemaVersion = 1

// capabilityFS holds the reference, one file per topic. It is part of the
// binary: showing it reads no source, network or database.
//
//go:embed capabilities/*.json
var capabilityFS embed.FS

// capabilityTopics are the topics in the order they are listed.
var capabilityTopics = []string{"scaffold", "orm", "auth", "migrations", "client", "jobs", "errors"}

// capabilityAll is the pseudo topic of the cross-topic index.
const capabilityAll = "all"

// capabilityPackage is the declarations a topic lists of one package.
type capabilityPackage struct {
	Package string   `json:"package"`
	Decls   []string `json:"decls"`
}

// capabilityData is a topic as its embedded file stores it.
type capabilityData struct {
	Topic      string              `json:"topic"`
	Summary    string              `json:"summary"`
	Imports    []string            `json:"imports"`
	Signatures []capabilityPackage `json:"signatures"`
	Example    string              `json:"example"`
	Notes      []string            `json:"notes"`
}

// Capability is one topic of the framework reference that `cake
// capabilities show <topic>` prints: the imports, the exact Go declarations,
// a compiled usage example and the defaults worth knowing.
type Capability struct {
	SchemaVersion int      `json:"schemaVersion"`
	GoCakeVersion string   `json:"gocakeVersion"`
	Topic         string   `json:"topic"`
	Summary       string   `json:"summary"`
	Imports       []string `json:"imports"`
	Signatures    []string `json:"signatures"`
	Example       string   `json:"example"`
	Notes         []string `json:"notes"`
}

// CapabilityTopic is a topic's entry in an index: its one-line description
// and, in the index of `all`, its imports and the names it declares.
type CapabilityTopic struct {
	Topic   string   `json:"topic"`
	Summary string   `json:"summary"`
	Imports []string `json:"imports,omitempty"`
	Index   []string `json:"index,omitempty"`
}

// CapabilityIndex is what `cake capabilities show` prints without a topic,
// and with `all`.
type CapabilityIndex struct {
	SchemaVersion int               `json:"schemaVersion"`
	GoCakeVersion string            `json:"gocakeVersion"`
	Topic         string            `json:"topic,omitempty"`
	Topics        []CapabilityTopic `json:"topics"`
}

// loadCapabilities decodes the embedded topics once. A topic that is
// missing or malformed is a build defect, which the tests catch.
var loadCapabilities = sync.OnceValues(func() (map[string]capabilityData, error) {
	out := make(map[string]capabilityData, len(capabilityTopics))
	for _, topic := range capabilityTopics {
		raw, err := capabilityFS.ReadFile("capabilities/" + topic + ".json")
		if err != nil {
			return nil, err
		}
		var data capabilityData
		if err := json.Unmarshal(raw, &data); err != nil {
			return nil, fmt.Errorf("capabilities/%s.json: %w", topic, err)
		}
		if data.Topic != topic {
			return nil, fmt.Errorf("capabilities/%s.json describes topic %q", topic, data.Topic)
		}
		out[topic] = data
	}
	return out, nil
})

// CapabilitiesCommand prints the offline framework reference (`cake
// capabilities show [topic|all]`). It needs no application.
type CapabilitiesCommand struct{ console.BaseCommand }

// NewCapabilitiesCommand returns the `capabilities show` command.
func NewCapabilitiesCommand() *CapabilitiesCommand { return &CapabilitiesCommand{} }

// Description describes the command in the help listing.
func (c *CapabilitiesCommand) Description() string {
	return "Show the framework reference for a topic: imports, Go signatures, an example and defaults."
}

// BuildOptionParser defines the optional topic argument and --json.
func (c *CapabilitiesCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name: "topic",
			Help: "One of " + strings.Join(capabilityTopics, ", ") + ", or all. Without it the topics are listed.",
		}).
		AddOption(console.OptionConfig{
			Name:    "json",
			Boolean: true,
			Help:    "Output machine-readable JSON.",
		})
}

// Execute prints the topic index, one topic, or the cross-topic index.
func (c *CapabilitiesCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	asJSON, _ := args.BooleanOption("json")
	topic := ""
	if args.HasArgumentAt(0) {
		var err error
		if topic, err = args.ArgumentAt(0); err != nil {
			return console.CodeError, err
		}
	}
	topics, err := loadCapabilities()
	if err != nil {
		return console.CodeError, err
	}

	var text string
	var payload any
	switch data, known := topics[topic]; {
	case topic == "" || topic == capabilityAll:
		index := capabilityIndex(topics, topic == capabilityAll)
		text, payload = formatCapabilityIndex(index), index
	case known:
		capability := newCapability(data)
		text, payload = formatCapability(capability, data), capability
	default:
		io.Error(fmt.Sprintf("Unknown capabilities topic %q. Valid topics: %s, %s", topic, strings.Join(capabilityTopics, ", "), capabilityAll))
		return console.CodeError, nil
	}

	io.SetOutputAs(console.Raw)
	if asJSON {
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return console.CodeError, err
		}
		text = string(raw)
	}
	io.Out(text)
	return console.CodeSuccess, nil
}

func newCapability(data capabilityData) Capability {
	out := Capability{
		SchemaVersion: capabilitiesSchemaVersion,
		GoCakeVersion: version(),
		Topic:         data.Topic,
		Summary:       data.Summary,
		Imports:       nonNil(data.Imports),
		Signatures:    []string{},
		Example:       data.Example,
		Notes:         nonNil(data.Notes),
	}
	for _, pkg := range data.Signatures {
		out.Signatures = append(out.Signatures, pkg.Decls...)
	}
	return out
}

// formatCapability is the text form of a topic: the declarations stand
// under the package that owns them.
func formatCapability(c Capability, data capabilityData) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (gocake %s): %s\n", c.Topic, c.GoCakeVersion, c.Summary)
	for _, imp := range c.Imports {
		fmt.Fprintf(&b, "import %q\n", imp)
	}
	for _, pkg := range data.Signatures {
		fmt.Fprintf(&b, "\n// package %s\n", pkg.Package[strings.LastIndex(pkg.Package, "/")+1:])
		for _, decl := range pkg.Decls {
			b.WriteString(decl + "\n")
		}
	}
	b.WriteString("\nExample:\n" + c.Example + "\n\nNotes:\n")
	for _, note := range c.Notes {
		b.WriteString("- " + note + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

var (
	declFunc = regexp.MustCompile(`^func (?:\([a-z]+ \*?([A-Za-z]+)[^)]*\) )?([A-Za-z0-9_]+)`)
	declType = regexp.MustCompile(`^type ([A-Za-z0-9_]+)`)
)

// listedNames gives the names that start a declaration list: A, B and C
// of "A, B, C T".
func listedNames(list string) []string {
	var names []string
	for _, word := range strings.Fields(list) {
		name := strings.TrimSuffix(word, ",")
		names = append(names, name)
		if name == word {
			break
		}
	}
	return names
}

// declNames is the compact index of a declaration: "NewAPI",
// "Scaffold.ScopedFind", "Scaffold{Writes FormFields}", "ErrEgressBlocked".
func declNames(decl string) []string {
	lines := strings.Split(decl, "\n")
	if m := declFunc.FindStringSubmatch(lines[0]); m != nil {
		if m[1] != "" {
			return []string{m[1] + "." + m[2]}
		}
		return []string{m[2]}
	}
	if m := declType.FindStringSubmatch(lines[0]); m != nil {
		var fields []string
		for _, line := range lines[1:] {
			// A named field; an embedded one ("pkg.Type") is no name.
			if field, ok := strings.CutPrefix(line, "\t"); ok && strings.Contains(field, " ") {
				fields = append(fields, listedNames(field)...)
			}
		}
		if len(fields) == 0 {
			return []string{m[1]}
		}
		return []string{m[1] + "{" + strings.Join(fields, " ") + "}"}
	}
	for _, kind := range []string{"const ", "var "} {
		if list, ok := strings.CutPrefix(lines[0], kind); ok {
			return listedNames(list)
		}
	}
	return nil
}

// capabilityIndex lists the topics; with names, also what each declares.
func capabilityIndex(topics map[string]capabilityData, names bool) CapabilityIndex {
	index := CapabilityIndex{
		SchemaVersion: capabilitiesSchemaVersion,
		GoCakeVersion: version(),
		Topics:        make([]CapabilityTopic, 0, len(capabilityTopics)),
	}
	if names {
		index.Topic = capabilityAll
	}
	for _, topic := range capabilityTopics {
		data := topics[topic]
		entry := CapabilityTopic{Topic: topic, Summary: data.Summary}
		if names {
			entry.Imports = data.Imports
			for _, pkg := range data.Signatures {
				short := pkg.Package[strings.LastIndex(pkg.Package, "/")+1:]
				for _, decl := range pkg.Decls {
					for _, name := range declNames(decl) {
						entry.Index = append(entry.Index, short+"."+name)
					}
				}
			}
		}
		index.Topics = append(index.Topics, entry)
	}
	return index
}

// formatCapabilityIndex is the text form of an index: one line per topic,
// followed in the index of `all` by the names the topic declares.
func formatCapabilityIndex(index CapabilityIndex) string {
	var b strings.Builder
	fmt.Fprintf(&b, "GoCake capabilities (gocake %s). Details: cake capabilities show <topic>\n", index.GoCakeVersion)
	for _, t := range index.Topics {
		if len(t.Index) == 0 {
			fmt.Fprintf(&b, "%-10s  %s\n", t.Topic, t.Summary)
			continue
		}
		fmt.Fprintf(&b, "\n%s: %s\n", t.Topic, strings.Join(t.Index, " "))
	}
	return strings.TrimRight(b.String(), "\n")
}

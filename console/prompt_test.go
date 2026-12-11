package console_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// Ports: Console/ConsoleOptionParserTest::testAddOptionWithPrompt, Console/ConsoleOptionParserTest::testAddOptionWithPromptAndRequired, Console/ConsoleOptionParserTest::testAddOptionWithPromptAndProvidedValue, Console/ConsoleOptionParserTest::testAddOptionWithPromptAndOptions
//
// An option with a prompt asks for its value when the command line does not
// give it, and keeps asking until the answer is one of its choices.
func TestOptionPrompts(t *testing.T) {
	question := "<question>What is your favorite?</question>\n> "
	cases := []struct {
		name     string
		cfg      console.OptionConfig
		argv     []string
		replies  []string
		messages []string
	}{
		{"prompt", console.OptionConfig{Name: "color", Prompt: "What is your favorite?"}, nil, []string{"red"}, []string{question}},
		{"required", console.OptionConfig{Name: "color", Prompt: "What is your favorite?", Required: true}, nil, []string{"red"}, []string{question}},
		{"provided", console.OptionConfig{Name: "color", Prompt: "What is your favorite?"}, []string{"--color", "red"}, nil, nil},
		{"choices", console.OptionConfig{Name: "color", Prompt: "What is your favorite?", Required: true, Choices: []string{"red", "green", "blue"}},
			nil, []string{"purple", "red"}, []string{
				"<question>What is your favorite?</question> (red/green/blue) \n> ",
				"<question>What is your favorite?</question> (red/green/blue) \n> ",
			}},
	}
	for _, c := range cases {
		parser := console.NewOptionParser("test", false).AddOption(c.cfg)
		out := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, consoletest.NewStubOutput(), consoletest.NewStubInput(c.replies...))
		params, _, err := parser.Parse(c.argv, io)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if want := map[string]any{"color": "red", "help": false}; !reflect.DeepEqual(params, want) {
			t.Errorf("%s: params = %v, want %v", c.name, params, want)
		}
		if !reflect.DeepEqual(out.Messages(), c.messages) {
			t.Errorf("%s: messages = %q, want %q", c.name, out.Messages(), c.messages)
		}
	}
}

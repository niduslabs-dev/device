package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"niduslabs.dev/device/internal/protocol"
	"niduslabs.dev/device/internal/session"
)

const (
	flowUsage = "usage: device <id> run <file>, or run - to read the flow from standard input"
	// maxFlowBytes keeps a flow well inside what a runner reads.
	maxFlowBytes = 256 << 10
)

// flowForms are how the commands that take a ref elsewhere are written in a flow.
var flowForms = map[string]struct {
	words int
	form  string
}{
	"tap":  {2, "tap <label> [--contains] [--beside <text>] [--expect <label>]"},
	"hold": {2, "hold <label> [--contains] [--beside <text>]"},
	"type": {3, "type <label> <text> [--beside <text>]"},
}

// readFlow reads and checks a whole flow. The error lists every mistake with its line, and never the
// line's own words, because they could be text meant for a field.
func readFlow(path string, stdin io.Reader, now time.Time) ([]protocol.FlowStep, error) {
	from := stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, &session.Error{Code: "usage", Message: fmt.Sprintf("Could not read the flow: %v", err)}
		}
		defer file.Close()
		from = file
	}
	data, err := io.ReadAll(io.LimitReader(from, maxFlowBytes+1))
	if err != nil {
		return nil, &session.Error{Code: "usage", Message: fmt.Sprintf("Could not read the flow: %v", err)}
	}
	if len(data) > maxFlowBytes {
		return nil, usageError(fmt.Sprintf("A flow takes up to %d KB.", maxFlowBytes>>10))
	}
	return parseFlow(string(data), now)
}

func parseFlow(text string, now time.Time) ([]protocol.FlowStep, error) {
	var steps []protocol.FlowStep
	var mistakes []string
	lines := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	lines.Buffer(nil, maxFlowBytes+1)
	for number := 1; lines.Scan(); number++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		request, err := parseFlowLine(line, number, now)
		if err != nil {
			mistakes = append(mistakes, fmt.Sprintf("line %d: %v", number, err))
			continue
		}
		steps = append(steps, protocol.FlowStep{Line: number, Request: request})
	}
	if err := lines.Err(); err != nil {
		mistakes = append(mistakes, err.Error())
	}
	switch count := len(steps) + len(mistakes); {
	case count == 0:
		mistakes = append(mistakes, "The flow has no steps.")
	case count > protocol.MaxFlowSteps:
		mistakes = append(mistakes, fmt.Sprintf("A flow takes up to %d steps, and this one has %d.", protocol.MaxFlowSteps, count))
	}
	if len(mistakes) > 0 {
		return nil, usageError(strings.Join(mistakes, "\n") + "\nNothing was sent.")
	}
	return steps, nil
}

func parseFlowLine(line string, number int, now time.Time) (protocol.Request, error) {
	words, err := splitWords(line)
	if err != nil {
		return protocol.Request{}, err
	}
	if words[0] == "device" {
		return protocol.Request{}, errors.New("leave out device and the id, and start with the command")
	}
	if !slices.Contains(protocol.FlowOps, words[0]) {
		return protocol.Request{}, errors.New("a flow takes only " + strings.Join(protocol.FlowOps, ", "))
	}
	parsed, err := parseWords(append([]string{"flow"}, words...))
	form, labelled := flowForms[words[0]]
	switch {
	case err != nil && labelled && strings.HasPrefix(err.Error(), "usage:"):
		return protocol.Request{}, errors.New("write it as " + form.form)
	case err != nil:
		return protocol.Request{}, errors.New(strings.Replace(err.Error(), "usage: device <id> ", "write it as ", 1))
	case parsed.verb != words[0] || parsed.json:
		return protocol.Request{}, errors.New("--json, --help and --version don't go in a flow")
	}
	request := parsed.request
	if labelled {
		request.Label, request.Ref = request.Ref, ""
	}
	if err := request.ValidateStep(); request.Op != "shot" && err != nil {
		return protocol.Request{}, err
	}
	if request.Op == "shot" {
		// Without a path the line's number keeps two shots of a flow apart.
		request.Path, err = outputPath(request.Path, fmt.Sprintf("device-shot-line%d-", number), ".png", now)
	}
	return request, err
}

// splitWords splits a line into words with a shell's quotes and backslashes, and nothing else of a shell.
func splitWords(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	started := false
	var quote rune
	runes := []rune(line)
	for index := 0; index < len(runes); index++ {
		char := runes[index]
		switch {
		case quote == '\'' && char != '\'':
			word.WriteRune(char)
		case char == '\\':
			if index+1 == len(runes) {
				return nil, errors.New("a backslash at the end has nothing after it")
			}
			next := runes[index+1]
			if quote == '"' && !strings.ContainsRune("\"\\$`", next) {
				word.WriteRune(char)
				continue
			}
			index++
			word.WriteRune(next)
			started = true
		case quote != 0 && char == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(char)
		case char == '"' || char == '\'':
			quote, started = char, true
		case char == ' ' || char == '\t':
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(char)
			started = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c quote is not closed", quote)
	}
	if started {
		words = append(words, word.String())
	}
	return words, nil
}

// flowStepText is a step as it is shown. The text of a type and what follows a link's path are left out.
func flowStepText(request protocol.Request) string {
	words := []string{request.Op}
	add := func(texts ...string) {
		for _, text := range texts {
			if text != "" {
				words = append(words, shellWord(text))
			}
		}
	}
	app := request.App
	if _, link := protocol.Scheme(app); link {
		if cut := strings.IndexAny(app, "?#"); cut >= 0 {
			app = app[:cut] + "…"
		}
	}
	add(app, request.Direction, request.Label)
	add(request.Targets...)
	add(request.Setting, request.Value, request.Path)
	if request.Op == "type" {
		words = append(words, "…")
	}
	if request.Gone {
		words = append(words, "--gone")
	}
	if request.Contains {
		words = append(words, "--contains")
	}
	if request.Beside != "" {
		add("--beside", request.Beside)
	}
	if request.HasValue != "" {
		add("--value", request.HasValue)
	}
	if request.Expect != "" {
		add("--expect", request.Expect)
	}
	return strings.Join(words, " ")
}

func shellWord(text string) string {
	if strings.ContainsAny(text, " \t\"'\\#") {
		return strconv.Quote(text)
	}
	return text
}

// finishFlow adds to the answer what only the CLI knows: how each step is shown.
func finishFlow(response *protocol.Response, steps []protocol.FlowStep) {
	if response.Flow == nil {
		return
	}
	for index := range response.Flow.Steps {
		if index >= len(steps) {
			return
		}
		result := &response.Flow.Steps[index]
		result.Step = flowStepText(steps[index].Request)
		if result.Failed && response.Failure != nil {
			response.Failure.Message = fmt.Sprintf("line %d, %s: %s", result.Line, result.Step, response.Failure.Message)
		}
	}
}

// flowLines are the steps that worked, one on a line, and the total.
func flowLines(flow *protocol.Flow) string {
	var out strings.Builder
	worked := 0
	for _, step := range flow.Steps {
		if step.Failed {
			continue
		}
		worked++
		fmt.Fprintf(&out, "%s  line %d  %s\n", seconds(step.Milliseconds), step.Line, step.Step)
		if step.Note != "" {
			fmt.Fprintf(&out, "       %s\n", strings.ReplaceAll(step.Note, "\n", "\n       "))
		}
	}
	steps := "steps"
	if worked == 1 {
		steps = "step"
	}
	fmt.Fprintf(&out, "%d %s done in %s\n", worked, steps, strings.TrimSpace(seconds(flow.Milliseconds)))
	return out.String()
}

func seconds(milliseconds int64) string {
	return fmt.Sprintf("%5.1fs", float64(milliseconds)/1000)
}

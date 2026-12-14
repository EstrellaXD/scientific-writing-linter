// Command swlint checks scientific manuscripts in Markdown.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	swlint "github.com/EstrellaXD/scientific-writing-linter"
)

const usage = `Linter of scientific manuscripts in Markdown: prose, figure legends, field vocabulary and marks of language-model text.

    swlint                                  # everything that swlint.toml names
    swlint prose results.md                 # one scope, one part
    swlint legend fig2                      # one legend
    swlint canvas fig2                      # the figure file of one legend
    swlint --slop                           # only the marks of language-model text
    swlint --json                           # the findings as one JSON object, for other programs
    swlint draft.md --profile nature        # without swlint.toml: each file is one part
    swlint export                           # the parts, legends and rules as JSON, for the checks of other programs
    swlint terms SCOPE                      # the word rules of a scope on the texts of standard input (JSON)

A scope (prose, legend, canvas) limits the checks; a part or a legend name limits the files. Rules, limits and their sources:
rules/base.toml, the profiles and swlint.toml. Exit status 1 when an error is found.

    --errors              show errors only
    --select PATTERN ...  keep only the rules that match, for example 'ai-*'
    --slop                keep only the marks of language-model text
    --json                print the findings as one JSON object, each with its matched text
    --config PATH         path of swlint.toml; default: this folder or the nearest one above it
    --profile NAME        rule profile for files without swlint.toml: nature, leaf
    --extra FILE          findings and texts of other checks (JSON: scopes, findings, texts), joined to the report
    --version             print the version
`

type options struct {
	targets, selected, profiles []string
	scopes                      []string
	errors, slop, json          bool
	config, extra               string
}

func stop(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, "swlint: error: "+format+"\n", arguments...)
	os.Exit(2)
}

func parse(arguments []string) options {
	var out options
	selecting := false
	for i := 0; i < len(arguments); i++ {
		name, value, joined := strings.Cut(arguments[i], "=")
		if !strings.HasPrefix(name, "--") {
			if selecting {
				out.selected = append(out.selected, arguments[i])
			} else {
				out.targets = append(out.targets, arguments[i])
			}
			continue
		}
		selecting = false
		next := func() string {
			if joined {
				return value
			}
			if i++; i >= len(arguments) {
				stop("argument %s: expected one argument", name)
			}
			return arguments[i]
		}
		switch name {
		case "--help":
			fmt.Print(usage)
			os.Exit(0)
		case "--errors":
			out.errors = true
		case "--slop":
			out.slop = true
		case "--json":
			out.json = true
		case "--version":
			fmt.Println("swlint", swlint.Version)
			os.Exit(0)
		case "--config":
			out.config = next()
		case "--extra":
			out.extra = next()
		case "--profile":
			out.profiles = append(out.profiles, next())
		case "--select":
			selecting = true
			if joined {
				out.selected = append(out.selected, value)
			}
		default:
			stop("unrecognized arguments: %s", arguments[i])
		}
	}
	return out
}

func resolve(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved
	}
	return absolute
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func configured(args options) (string, error) {
	if args.config != "" {
		return args.config, nil
	}
	folder, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return swlint.FindConfig(folder), nil
}

// tool runs the commands that serve the checks of other programs: export and terms.
func tool(args options) error {
	config, err := configured(args)
	if err != nil {
		return err
	}
	if config == "" {
		stop("no %s in this folder or above it", swlint.ConfigName)
	}
	checked, err := swlint.Load(config)
	if err != nil {
		return err
	}
	var out any
	if args.targets[0] == "export" {
		out, err = checked.Export()
	} else {
		if len(args.targets) != 2 {
			stop("terms: name one scope, for example: swlint terms legend")
		}
		var read []swlint.Text
		if err := json.NewDecoder(os.Stdin).Decode(&read); err != nil {
			return fmt.Errorf("terms: the standard input is not a JSON list of texts: %w", err)
		}
		out, err = checked.Terms(args.targets[1], read)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(out)
}

func project(args options, names []string) (*swlint.Project, []string, error) {
	config, err := configured(args)
	if err != nil {
		return nil, nil, err
	}
	if config == "" {
		if len(names) == 0 || slices.ContainsFunc(names, func(n string) bool { return !isFile(n) }) {
			stop("no %s in this folder or above it: name the Markdown files to check", swlint.ConfigName)
		}
		found, err := swlint.FromFiles(names, args.profiles)
		return found, names, err
	}
	found, err := swlint.Load(config)
	if err != nil {
		return nil, nil, err
	}
	known := map[string]bool{}
	for _, part := range found.Parts {
		known[part.File] = true
	}
	for i, name := range names {
		if inside, err := filepath.Rel(found.Root, resolve(name)); err == nil && known[inside] {
			names[i] = inside
		}
	}
	for _, file := range found.LegendFiles {
		known[swlint.LegendName(file)] = true
	}
	if unknown := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return known[n] }); len(unknown) > 0 {
		choices := make([]string, 0, len(known))
		for name := range known {
			choices = append(choices, name)
		}
		sort.Strings(choices)
		stop("unknown target %s; choose from %s", strings.Join(unknown, ", "), strings.Join(append(slices.Clone(args.scopes), choices...), ", "))
	}
	return found, names, nil
}

func run() (int, error) {
	args := parse(os.Args[1:])
	if len(args.targets) > 0 && (args.targets[0] == "vocabulary" || args.targets[0] == "calibrate") {
		stop("%s is in the Python release 0.2.2 until it is written in Go: "+
			"uvx --from git+https://github.com/EstrellaXD/scientific-writing-linter@v0.2.2 swlint %s", args.targets[0], strings.Join(os.Args[1:], " "))
	}
	if len(args.targets) > 0 && (args.targets[0] == "export" || args.targets[0] == "terms") {
		if err := tool(args); err != nil {
			return 1, err
		}
		return 0, nil
	}
	var extra *swlint.Extra
	if args.extra != "" {
		data, err := os.ReadFile(args.extra)
		if err != nil {
			return 1, err
		}
		if err := json.Unmarshal(data, &extra); err != nil {
			return 1, fmt.Errorf("%s: %w", args.extra, err)
		}
		args.scopes = extra.Scopes
	}
	args.scopes = append(slices.Clone(swlint.Scopes), args.scopes...)
	var scopes, names []string
	for _, target := range args.targets {
		if slices.Contains(args.scopes, target) {
			scopes = append(scopes, target)
		} else {
			names = append(names, target)
		}
	}
	if len(scopes) == 0 {
		scopes = args.scopes
	}
	checked, names, err := project(args, names)
	if err != nil {
		return 1, err
	}
	found, err := checked.Collect(scopes, names, extra)
	if err != nil {
		return 1, err
	}
	patterns := args.selected
	if args.slop {
		patterns = append(patterns, swlint.Slop...)
	}
	if len(patterns) > 0 {
		found = swlint.Select(found, patterns)
	}
	shown := found
	if args.errors {
		shown = slices.DeleteFunc(slices.Clone(found), func(f swlint.Finding) bool { return f.Severity != "error" })
	}
	if args.json {
		err = swlint.WriteJSON(os.Stdout, shown)
	} else {
		err = checked.WriteText(os.Stdout, found, shown, scopes, names)
	}
	if err != nil {
		return 1, err
	}
	if swlint.HasError(found) {
		return 1, nil
	}
	return 0, nil
}

func main() {
	status, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "swlint:", err)
	}
	os.Exit(status)
}

package swlint

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// ConfigName is the file that names the parts, the legends, the dictionaries and the rules of a manuscript.
const ConfigName = "swlint.toml"

const defaultKind = "results"

var (
	kinds     = []string{"abstract", "introduction", "results", "discussion", "methods", "supplement"}
	mainKinds = []string{"introduction", "results", "discussion"}
	bodyKinds = []string{"abstract", "introduction", "results", "discussion"}
)

// Part is one Markdown file of the manuscript and its kind (abstract, introduction, results, ...).
type Part struct {
	File string `json:"file"`
	Kind string `json:"kind"`
}

type dictionary struct{ name, path string }

// Project is the manuscript that is checked: its folder, its parts, its legend files, its dictionaries and its rules.
type Project struct {
	Root         string
	Parts        []Part
	LegendFiles  []string
	Rules        *Rules
	dictionaries []dictionary
	llmTable     string
}

func (p *Project) kindOf(file string) (string, bool) {
	for _, part := range p.Parts {
		if part.File == file {
			return part.Kind, true
		}
	}
	return "", false
}

func (p *Project) filesOf(wanted ...string) []string {
	var out []string
	for _, part := range p.Parts {
		if slices.Contains(wanted, part.Kind) {
			out = append(out, part.File)
		}
	}
	return out
}

func (p *Project) read(file string) string {
	data, err := os.ReadFile(filepath.Join(p.Root, file))
	check(err)
	return newlines(data)
}

// FindConfig gives the configuration file of a folder or of the nearest folder above it; "" when there is none.
func FindConfig(start string) string {
	for folder := start; ; folder = filepath.Dir(folder) {
		if _, err := os.Stat(filepath.Join(folder, ConfigName)); err == nil {
			return filepath.Join(folder, ConfigName)
		}
		if folder == filepath.Dir(folder) {
			return ""
		}
	}
}

func realPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved, nil
	}
	return absolute, nil
}

// Load reads a configuration file and compiles its rules on top of the built-in rules and the profiles it names.
func Load(config string) (*Project, error) {
	resolved, err := realPath(config)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}
	layer, meta, err := decode(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config, err)
	}
	project := &Project{Root: filepath.Dir(resolved)}
	given := sub(layer, "parts")
	for _, key := range meta.Keys() {
		if len(key) != 2 || key[0] != "parts" {
			continue
		}
		kind := text(given[key[1]])
		if !slices.Contains(kinds, kind) {
			return nil, fmt.Errorf("%s: unknown part kind %s; choose from %s", config, kind, strings.Join(kinds, ", "))
		}
		project.Parts = append(project.Parts, Part{key[1], kind})
	}
	for _, glob := range texts(sub(layer, "legends")["files"]) {
		found, err := doublestar.Glob(os.DirFS(project.Root), glob)
		if err != nil {
			return nil, fmt.Errorf("%s: legend files %q: %w", config, glob, err)
		}
		sort.Slice(found, func(i, j int) bool {
			return slices.Compare(strings.Split(found[i], "/"), strings.Split(found[j], "/")) < 0
		})
		for _, path := range found {
			project.LegendFiles = append(project.LegendFiles, filepath.FromSlash(path))
		}
	}
	if needed := text(layer["swlint_version"]); older(Version, needed) {
		return nil, fmt.Errorf("%s needs swlint %s or newer; this is swlint %s", config, needed, Version)
	}
	profiles := texts(layer["profiles"])
	delete(layer, "swlint_version")
	delete(layer, "parts")
	delete(layer, "legends")
	delete(layer, "profiles")
	layers, err := builtins(profiles)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config, err)
	}
	if project.Rules, err = compileRules(append(layers, layer)); err != nil {
		return nil, fmt.Errorf("%s: %w", config, err)
	}
	vocabulary := sub(project.Rules.Table, "vocabulary")
	paths := sub(vocabulary, "dictionaries")
	for _, key := range meta.Keys() {
		if len(key) == 3 && key[0] == "vocabulary" && key[1] == "dictionaries" {
			project.dictionaries = append(project.dictionaries, dictionary{key[2], filepath.Join(project.Root, text(paths[key[2]]))})
		}
	}
	if path, given := vocabulary["llm_table"].(string); given {
		project.llmTable = filepath.Join(project.Root, path)
	}
	return project, nil
}

// older says whether version a stands before version b; each is a list of numbers with points.
func older(a, b string) bool {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(left), len(right)) {
		var x, y int
		if i < len(left) {
			x, _ = strconv.Atoi(left[i])
		}
		if i < len(right) {
			y, _ = strconv.Atoi(right[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func builtins(profiles []string) ([]table, error) {
	var layers []table
	for _, name := range append([]string{"base"}, profiles...) {
		layer, err := builtin(name)
		if err != nil {
			return nil, err
		}
		layers = append(layers, layer)
	}
	return layers, nil
}

// FromFiles makes a project without a configuration file: each file is one part, its kind read from the file name.
func FromFiles(files, profiles []string) (*Project, error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	project := &Project{Root: root}
	for _, file := range files {
		kind := defaultKind
		for _, known := range kinds {
			if strings.Contains(strings.ToLower(filepath.Base(file)), known) {
				kind = known
				break
			}
		}
		if _, listed := project.kindOf(file); !listed {
			project.Parts = append(project.Parts, Part{file, kind})
		}
	}
	layers, err := builtins(profiles)
	if err != nil {
		return nil, err
	}
	project.Rules, err = compileRules(layers)
	return project, err
}

func (p *Project) llmRows() []string {
	var data []byte
	var err error
	if p.llmTable == "" {
		data, err = packaged.ReadFile("data/llm-excess-words.tsv")
	} else {
		data, err = os.ReadFile(p.llmTable)
	}
	check(err)
	return lines(newlines(data))
}

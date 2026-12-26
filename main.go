package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	upstreamRepo   = "/v2fly/domain-list-community"
	assetName      = "dlc.dat_plain.yml"
	maxSourceBytes = 32 << 20
	manifestName   = "manifest.json"
	schemaVersion  = 1
)

type provenance struct {
	Source  string `json:"source"`
	Release string `json:"release,omitempty"`
	SHA256  string `json:"sha256"`
}

type ruleType string

const (
	exact   ruleType = "DOMAIN"
	suffix  ruleType = "DOMAIN-SUFFIX"
	keyword ruleType = "DOMAIN-KEYWORD"
	regex   ruleType = "regexp"
)

type rule struct {
	kind  ruleType
	value string
}

type taggedRule struct {
	rule
	attributes []string
}

type sourceList struct {
	name  string
	rules []taggedRule
}

type listID struct {
	Category  string `json:"category"`
	Attribute string `json:"attribute,omitempty"`
}

func (id listID) path() string {
	if id.Attribute == "" {
		return id.Category + ".list"
	}
	return "attributes/" + id.Category + "/" + id.Attribute + ".list"
}

func (id listID) valid() bool {
	return validName(id.Category, "-!") &&
		(id.Attribute == "" || validName(id.Attribute, "!"))
}

type ruleCounts struct {
	Domain        int `json:"DOMAIN"`
	DomainSuffix  int `json:"DOMAIN-SUFFIX"`
	DomainKeyword int `json:"DOMAIN-KEYWORD"`
}

func (counts *ruleCounts) add(kind ruleType) {
	switch kind {
	case exact:
		counts.Domain++
	case suffix:
		counts.DomainSuffix++
	case keyword:
		counts.DomainKeyword++
	}
}

type ruleset struct {
	listID
	Path           string     `json:"path"`
	Bytes          int        `json:"bytes"`
	SHA256         string     `json:"sha256"`
	Rules          int        `json:"rules"`
	RuleCounts     ruleCounts `json:"rule_counts"`
	SkippedRegex   int        `json:"skipped_regex"`
	RedundantRules int        `json:"redundant_rules"`
}

type omittedRuleset struct {
	listID
	SkippedRegex int `json:"skipped_regex"`
}

type manifest struct {
	SchemaVersion       int              `json:"schema_version"`
	Upstream            provenance       `json:"upstream"`
	TotalRulesets       int              `json:"total_rulesets"`
	TotalRules          int              `json:"total_rules"`
	TotalSkippedRegex   int              `json:"total_skipped_regex"`
	TotalRedundantRules int              `json:"total_redundant_rules"`
	Rulesets            []ruleset        `json:"rulesets"`
	OmittedRulesets     []omittedRuleset `json:"omitted_rulesets"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("shadowrocket-lists", flag.ContinueOnError)
	flags.SetOutput(stderr)
	source := flags.String("source", "", "load a local V2Fly YAML export")
	release := flags.String("release", "", "download a specific V2Fly release tag (default: latest)")
	output := flags.String("output", "shadowrocket", "directory reserved for generated files")
	validate := flags.Bool("validate", false, "validate existing output without fetching upstream")
	verbose := flags.Bool("verbose", false, "print per-ruleset generation statistics")
	maxDrop := flags.Float64("max-drop", 20, "maximum allowed percentage decrease in rules or rulesets")
	allowDrop := flags.Bool("allow-large-drop", false, "allow a reviewed decrease beyond --max-drop")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *output == "" {
		return errors.New("expected flags only and a non-empty output directory")
	}
	if math.IsNaN(*maxDrop) || *maxDrop < 0 || *maxDrop > 100 {
		return errors.New("--max-drop must be between 0 and 100")
	}
	if (*source != "" && *release != "") || (*validate && (*source != "" || *release != "")) {
		return errors.New("--source, --release and --validate are mutually exclusive")
	}
	if *validate {
		m, err := validateOutput(*output)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "Validated %d rulesets and %d rules.\n", m.TotalRulesets, m.TotalRules)
		return err
	}

	start := time.Now()
	var log io.Writer
	if *verbose {
		log = stdout
	}
	var (
		data []byte
		info provenance
		err  error
	)
	if *source != "" {
		data, err = readFile(*source, maxSourceBytes)
		info = provenance{Source: "local", SHA256: digest(data)}
	} else {
		client := &http.Client{Timeout: 45 * time.Second}
		data, info, err = fetchSource(context.Background(), client, "https://api.github.com", "https://github.com", *release)
	}
	if err != nil {
		return err
	}
	lists, err := parseSource(data)
	if err != nil {
		return err
	}
	m, err := generate(*output, info, lists, *maxDrop, *allowDrop, log)
	if err != nil {
		return err
	}
	from := info.Release
	if from == "" {
		from = "local file"
	}
	_, err = fmt.Fprintf(stdout, "Upstream: %s (%s)\nProcessed %d upstream lists. Exported %d rules across %d rulesets. Removed %d redundant rules and skipped %d unsupported expressions. Took %s.\n",
		from, info.SHA256, len(lists), m.TotalRules, m.TotalRulesets, m.TotalRedundantRules, m.TotalSkippedRegex, time.Since(start).Round(time.Millisecond))
	return err
}

func fetchSource(ctx context.Context, client *http.Client, api, downloads, tag string) ([]byte, provenance, error) {
	releasePath := "/releases/latest"
	if tag != "" {
		if !validRelease(tag) {
			return nil, provenance{}, fmt.Errorf("invalid release tag %q", tag)
		}
		releasePath = "/releases/tags/" + tag
	}
	body, err := download(ctx, client, api+"/repos"+upstreamRepo+releasePath, 2<<20)
	if err != nil {
		return nil, provenance{}, err
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, provenance{}, fmt.Errorf("decode GitHub release: %w", err)
	}
	if !validRelease(release.Tag) || (tag != "" && tag != release.Tag) {
		return nil, provenance{}, fmt.Errorf("unexpected GitHub release tag %q", release.Tag)
	}
	base := downloads + upstreamRepo + "/releases/download/" + release.Tag + "/"
	checksum, err := download(ctx, client, base+assetName+".sha256sum", 4096)
	if err != nil {
		return nil, provenance{}, err
	}
	data, err := download(ctx, client, base+assetName, maxSourceBytes)
	if err != nil {
		return nil, provenance{}, err
	}
	hash, err := verifyChecksum(data, checksum)
	if err != nil {
		return nil, provenance{}, fmt.Errorf("release %s: %w", release.Tag, err)
	}
	return data, provenance{Source: "v2fly-release", Release: release.Tag, SHA256: hash}, nil
}

func download(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 250 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "shadowrocket-lists")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = errors.Join(fmt.Errorf("HTTP %s", resp.Status), resp.Body.Close())
			if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				continue
			}
			break
		}
		data, err := readBounded(resp.Body, limit)
		lastErr = errors.Join(err, resp.Body.Close())
		if lastErr == nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("download %s: %w", url, lastErr)
}

func verifyChecksum(data, checksum []byte) (string, error) {
	fields := bytes.Fields(checksum)
	if len(fields) != 2 || strings.TrimPrefix(string(fields[1]), "*") != assetName || !validDigest(string(fields[0])) {
		return "", fmt.Errorf("invalid SHA-256 checksum file for %s", assetName)
	}
	actual := digest(data)
	if !strings.EqualFold(string(fields[0]), actual) {
		return "", fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, fields[0], actual)
	}
	return actual, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func validRelease(tag string) bool {
	return len(tag) > 0 && len(tag) <= 128 && asciiAlnum(tag[0]) &&
		!strings.ContainsFunc(tag, func(c rune) bool {
			return c > unicode.MaxASCII || (!asciiAlnum(byte(c)) && c != '.' && c != '-' && c != '_')
		})
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read %q: expected a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, err := readBounded(f, limit)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	return data, nil
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("content exceeds %d bytes", limit)
	}
	return data, nil
}

func parseSource(data []byte) ([]sourceList, error) {
	var input struct {
		Lists []struct {
			Name   yaml.Node `yaml:"name"`
			Length int       `yaml:"length"`
			Rules  []string  `yaml:"rules"`
		} `yaml:"lists"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&input); err != nil {
		return nil, fmt.Errorf("decode V2Fly YAML: %w", err)
	}
	var trailing yaml.Node
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("expected a single V2Fly YAML document")
	}
	if len(input.Lists) == 0 {
		return nil, errors.New("upstream YAML contains no lists")
	}
	lists := make([]sourceList, 0, len(input.Lists))
	names := make(map[string]bool, len(input.Lists))
	for _, item := range input.Lists {
		name := item.Name.Value
		if item.Name.ShortTag() != "!!str" || !validName(name, "-!") {
			return nil, fmt.Errorf("invalid upstream list name %q", name)
		}
		if names[name] {
			return nil, fmt.Errorf("duplicate upstream list %q", name)
		}
		names[name] = true
		if item.Length <= 0 || item.Length != len(item.Rules) {
			return nil, fmt.Errorf("list %q has invalid length: declared %d, found %d rules", name, item.Length, len(item.Rules))
		}
		list := sourceList{name: name, rules: make([]taggedRule, 0, item.Length)}
		for i, raw := range item.Rules {
			r, err := parseRule(raw)
			if err != nil {
				return nil, fmt.Errorf("list %q, rule %d: %w", name, i+1, err)
			}
			list.rules = append(list.rules, r)
		}
		lists = append(lists, list)
	}
	slices.SortFunc(lists, func(a, b sourceList) int { return cmp.Compare(a.name, b.name) })
	return lists, nil
}

func parseRule(raw string) (taggedRule, error) {
	typ, value, ok := strings.Cut(raw, ":")
	if !ok || !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(c rune) bool {
		return unicode.IsSpace(c) || unicode.IsControl(c)
	}) {
		return taggedRule{}, fmt.Errorf("invalid rule %q", raw)
	}
	var entry taggedRule
	switch typ {
	case "full":
		entry.kind = exact
	case "domain":
		entry.kind = suffix
	case "keyword":
		entry.kind = keyword
	case "regexp":
		entry.kind = regex
	default:
		return taggedRule{}, fmt.Errorf("unsupported upstream rule type %q", typ)
	}
	// The datdump format appends tags as :@attr1,@attr2.
	if i := strings.LastIndex(value, ":@"); i >= 0 {
		for token := range strings.SplitSeq(value[i+1:], ",") {
			attr, ok := strings.CutPrefix(token, "@")
			if !ok || !validName(attr, "!") {
				return taggedRule{}, fmt.Errorf("invalid attribute %q in %q", token, raw)
			}
			entry.attributes = append(entry.attributes, attr)
		}
		slices.Sort(entry.attributes)
		entry.attributes = slices.Compact(entry.attributes)
		value = value[:i]
	}
	if entry.kind == exact || entry.kind == suffix {
		if strings.ContainsFunc(value, func(c rune) bool { return c > unicode.MaxASCII }) {
			return taggedRule{}, fmt.Errorf("invalid %s value %q", typ, value)
		}
		value = strings.ToLower(value)
	}
	if !validValue(entry.kind, value) {
		return taggedRule{}, fmt.Errorf("invalid %s value %q", typ, value)
	}
	entry.value = value
	return entry, nil
}

func validValue(kind ruleType, value string) bool {
	if value == "" {
		return false
	}
	switch kind {
	case exact, suffix:
		if len(value) > 253 {
			return false
		}
		for label := range strings.SplitSeq(value, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return false
			}
			for i := range len(label) {
				if !lowerAlnum(label[i]) && label[i] != '-' {
					return false
				}
			}
		}
		return true
	case keyword:
		for i := range len(value) {
			if !asciiAlnum(value[i]) && value[i] != '.' && value[i] != '-' {
				return false
			}
		}
		return true
	case regex:
		_, err := regexp.Compile(value)
		return err == nil
	default:
		return false
	}
}

func asciiAlnum(c byte) bool {
	return lowerAlnum(c) || c >= 'A' && c <= 'Z'
}

func lowerAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func validName(name, extra string) bool {
	if name == "" || len(name) > 250 {
		return false
	}
	for i := range len(name) {
		if !lowerAlnum(name[i]) && !strings.ContainsRune(extra, rune(name[i])) {
			return false
		}
	}
	// These components are reserved on Windows even with an extension.
	switch name {
	case "con", "prn", "aux", "nul":
		return false
	}
	if len(name) == 4 && (strings.HasPrefix(name, "com") || strings.HasPrefix(name, "lpt")) {
		return name[3] < '0' || name[3] > '9'
	}
	return true
}

func compareRules(a, b rule) int {
	return cmp.Or(cmp.Compare(a.value, b.value), cmp.Compare(a.kind, b.kind))
}

func optimize(input []rule) []rule {
	seen := make(map[rule]bool, len(input))
	for _, r := range input {
		seen[r] = true
	}
	result := make([]rule, 0, len(seen))
	for r := range seen {
		if r.kind == keyword || !coveredBySuffix(r, seen) {
			result = append(result, r)
		}
	}
	slices.SortFunc(result, compareRules)
	return result
}

func coveredBySuffix(r rule, seen map[rule]bool) bool {
	value := r.value
	if r.kind == exact && seen[rule{suffix, value}] {
		return true
	}
	for {
		_, parent, ok := strings.Cut(value, ".")
		if !ok {
			return false
		}
		if seen[rule{suffix, parent}] {
			return true
		}
		value = parent
	}
}

func generate(output string, info provenance, lists []sourceList, maxDrop float64, allowDrop bool, verbose io.Writer) (_ manifest, retErr error) {
	output, err := filepath.Abs(output)
	if err != nil {
		return manifest{}, err
	}
	parent, name := filepath.Dir(output), filepath.Base(output)
	if parent == output {
		return manifest{}, errors.New("output cannot be a filesystem root")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return manifest{}, err
	}
	relative, err := filepath.Rel(output, cwd)
	if err == nil && filepath.IsLocal(relative) {
		return manifest{}, errors.New("output cannot contain the working directory")
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return manifest{}, err
	}
	lock := output + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return manifest{}, fmt.Errorf("acquire output lock %q: %w", lock, err)
	}
	defer func() { retErr = errors.Join(retErr, os.Remove(lock)) }()

	before, err := inspectPrevious(output)
	if err != nil {
		return manifest{}, fmt.Errorf("inspect existing output: %w", err)
	}
	stage, err := os.MkdirTemp(parent, "."+name+"-stage-")
	if err != nil {
		return manifest{}, err
	}
	keepStage := false
	defer func() {
		if !keepStage {
			retErr = errors.Join(retErr, os.RemoveAll(stage))
		}
	}()

	next := filepath.Join(stage, "new")
	if err := os.Mkdir(next, 0755); err != nil {
		return manifest{}, err
	}
	m, err := buildOutput(next, info, lists, verbose)
	if err != nil {
		return manifest{}, err
	}
	validated, err := validateOutput(next)
	if err != nil {
		return manifest{}, fmt.Errorf("validate staged output: %w", err)
	}
	if !allowDrop {
		if err := checkReduction(before, countOutput(validated), maxDrop); err != nil {
			return manifest{}, err
		}
	}
	previous := filepath.Join(stage, "previous")
	keepStage, err = replaceOutput(output, next, previous, before.exists)
	if err != nil {
		return manifest{}, err
	}
	return m, nil
}

func replaceOutput(output, next, previous string, hasPrevious bool) (keepBackup bool, err error) {
	if hasPrevious {
		if err := os.Rename(output, previous); err != nil {
			return false, fmt.Errorf("back up existing output: %w", err)
		}
	}
	if err := os.Rename(next, output); err != nil {
		if hasPrevious {
			if restoreErr := os.Rename(previous, output); restoreErr != nil {
				return true, fmt.Errorf("replace output: %w; restore failed: %w; backup at %s", err, restoreErr, previous)
			}
		}
		return false, fmt.Errorf("replace output: %w", err)
	}
	return false, nil
}

func buildOutput(dir string, info provenance, lists []sourceList, verbose io.Writer) (manifest, error) {
	m := manifest{SchemaVersion: schemaVersion, Upstream: info, OmittedRulesets: []omittedRuleset{}}
	for _, list := range lists {
		primary := make([]rule, 0, len(list.rules))
		attributes := make(map[string][]rule)
		for _, tagged := range list.rules {
			primary = append(primary, tagged.rule)
			for _, attribute := range tagged.attributes {
				attributes[attribute] = append(attributes[attribute], tagged.rule)
			}
		}
		if err := exportRuleset(dir, &m, listID{Category: list.name}, primary, verbose); err != nil {
			return manifest{}, err
		}
		var names []string
		for attr := range attributes {
			names = append(names, attr)
		}
		slices.Sort(names)
		for _, attr := range names {
			id := listID{Category: list.name, Attribute: attr}
			if err := exportRuleset(dir, &m, id, attributes[attr], verbose); err != nil {
				return manifest{}, err
			}
		}
	}
	if len(m.Rulesets) == 0 {
		return manifest{}, errors.New("upstream contains no exportable rulesets")
	}
	slices.SortFunc(m.Rulesets, func(a, b ruleset) int { return cmp.Compare(a.Path, b.Path) })
	slices.SortFunc(m.OmittedRulesets, func(a, b omittedRuleset) int {
		return cmp.Compare(a.path(), b.path())
	})
	m.TotalRulesets, m.TotalRules, m.TotalSkippedRegex, m.TotalRedundantRules = manifestTotals(m)
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return manifest{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), append(body, '\n'), 0644); err != nil {
		return manifest{}, err
	}
	return m, nil
}

func exportRuleset(dir string, m *manifest, id listID, input []rule, verbose io.Writer) error {
	if !id.valid() {
		return fmt.Errorf("invalid output identity %+v", id)
	}
	supported := make([]rule, 0, len(input))
	for _, r := range input {
		if r.kind != regex {
			supported = append(supported, r)
		}
	}
	skipped := len(input) - len(supported)
	if len(supported) == 0 {
		m.OmittedRulesets = append(m.OmittedRulesets, omittedRuleset{id, skipped})
		if verbose != nil {
			_, err := fmt.Fprintf(verbose, "%s: omitted, skipped %d unsupported expressions\n", id.path(), skipped)
			return err
		}
		return nil
	}
	rules := optimize(supported)
	var body strings.Builder
	var counts ruleCounts
	for _, r := range rules {
		body.WriteString(string(r.kind))
		body.WriteByte(',')
		body.WriteString(r.value)
		body.WriteByte('\n')
		counts.add(r.kind)
	}
	data := []byte(body.String())
	path := id.path()
	filename := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filename, data, 0644); err != nil {
		return err
	}
	redundant := len(supported) - len(rules)
	m.Rulesets = append(m.Rulesets, ruleset{
		listID: id, Path: path, Bytes: len(data), SHA256: digest(data), Rules: len(rules),
		RuleCounts: counts, SkippedRegex: skipped, RedundantRules: redundant,
	})
	if verbose != nil {
		_, err := fmt.Fprintf(verbose, "%s: %d rules, removed %d, skipped %d\n", path, len(rules), redundant, skipped)
		return err
	}
	return nil
}

func manifestTotals(m manifest) (lists, rules, skipped, redundant int) {
	lists = len(m.Rulesets)
	for _, entry := range m.Rulesets {
		rules += entry.Rules
		skipped += entry.SkippedRegex
		redundant += entry.RedundantRules
	}
	for _, entry := range m.OmittedRulesets {
		skipped += entry.SkippedRegex
	}
	return lists, rules, skipped, redundant
}

func validateOutput(dir string) (manifest, error) {
	var m manifest
	root, err := os.Lstat(dir)
	if err != nil {
		return m, err
	}
	if !root.IsDir() {
		return m, fmt.Errorf("output %q is not a directory", dir)
	}
	manifestPath := filepath.Join(dir, manifestName)
	info, err := os.Lstat(manifestPath)
	if err != nil {
		return m, err
	}
	if !info.Mode().IsRegular() {
		return m, fmt.Errorf("%s is not a regular file", manifestPath)
	}
	data, err := readFile(manifestPath, maxSourceBytes)
	if err != nil {
		return m, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&m); err != nil {
		return m, fmt.Errorf("decode manifest: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return m, errors.New("expected a single JSON manifest")
	}
	if err := validateManifest(m); err != nil {
		return m, err
	}

	expected := make(map[string]ruleset, len(m.Rulesets))
	dirs := make(map[string]bool)
	for _, entry := range m.Rulesets {
		expected[entry.Path] = entry
		if entry.Attribute != "" {
			dirs["attributes"] = true
			dirs["attributes/"+entry.Category] = true
		}
	}
	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if (d.IsDir() && dirs[rel]) || rel == manifestName {
			return nil
		}
		entry, ok := expected[rel]
		if !ok || !d.Type().IsRegular() {
			return fmt.Errorf("unexpected output entry %q", rel)
		}
		body, err := readFile(path, maxSourceBytes)
		if err != nil {
			return err
		}
		if len(body) != entry.Bytes || digest(body) != entry.SHA256 {
			return fmt.Errorf("manifest size or checksum mismatch for %q", rel)
		}
		rules, counts, err := inspectRules(body)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if len(rules) != entry.Rules || counts != entry.RuleCounts {
			return fmt.Errorf("manifest rule counts mismatch for %q", rel)
		}
		if !slices.Equal(rules, optimize(rules)) {
			return fmt.Errorf("rules in %q are unsorted or redundant", rel)
		}
		delete(expected, rel)
		return nil
	})
	if err != nil {
		return m, err
	}
	if len(expected) != 0 {
		return m, fmt.Errorf("%d manifest rulesets are missing", len(expected))
	}
	return m, nil
}

func validateManifest(m manifest) error {
	if m.SchemaVersion != schemaVersion || len(m.Rulesets) == 0 {
		return errors.New("invalid manifest schema or empty ruleset catalog")
	}
	if !validDigest(m.Upstream.SHA256) ||
		!(m.Upstream.Source == "v2fly-release" && validRelease(m.Upstream.Release) ||
			m.Upstream.Source == "local" && m.Upstream.Release == "") {
		return errors.New("invalid manifest provenance")
	}
	paths := make(map[string]bool, len(m.Rulesets)+len(m.OmittedRulesets))
	last := ""
	for _, entry := range m.Rulesets {
		if !entry.valid() || entry.Path != entry.path() || entry.Path <= last ||
			!validDigest(entry.SHA256) || entry.Bytes <= 0 || entry.Rules <= 0 ||
			entry.SkippedRegex < 0 || entry.RedundantRules < 0 {
			return fmt.Errorf("invalid or unsorted manifest entry %q", entry.Path)
		}
		last = entry.Path
		paths[entry.Path] = true
	}
	for _, entry := range m.Rulesets {
		if !paths[entry.Category+".list"] {
			return fmt.Errorf("missing primary ruleset for %q", entry.Path)
		}
	}
	last = ""
	for _, entry := range m.OmittedRulesets {
		path := entry.path()
		if !entry.valid() || entry.SkippedRegex <= 0 || path <= last || paths[path] {
			return fmt.Errorf("invalid or unsorted omitted ruleset %q", path)
		}
		last = path
		paths[path] = true
	}
	for _, entry := range m.OmittedRulesets {
		if !paths[entry.Category+".list"] {
			return fmt.Errorf("missing primary ruleset for %q", entry.path())
		}
	}
	lists, rules, skipped, redundant := manifestTotals(m)
	if m.TotalRulesets != lists || m.TotalRules != rules || m.TotalSkippedRegex != skipped || m.TotalRedundantRules != redundant {
		return errors.New("manifest totals mismatch")
	}
	return nil
}

func inspectRules(body []byte) ([]rule, ruleCounts, error) {
	var counts ruleCounts
	if len(body) == 0 || body[len(body)-1] != '\n' || !utf8.Valid(body) {
		return nil, counts, errors.New("expected non-empty UTF-8 rules with a final newline")
	}
	rules := make([]rule, 0, bytes.Count(body, []byte("\n")))
	for line := range strings.SplitSeq(string(body[:len(body)-1]), "\n") {
		typ, value, ok := strings.Cut(line, ",")
		kind := ruleType(typ)
		if !ok || (kind != exact && kind != suffix && kind != keyword) || !validValue(kind, value) {
			return nil, counts, fmt.Errorf("invalid rule %q", line)
		}
		rules = append(rules, rule{kind, value})
		counts.add(kind)
	}
	return rules, counts, nil
}

type outputCounts struct {
	exists                     bool
	lists, rules               int
	primaryLists, primaryRules int
}

func countOutput(m manifest) outputCounts {
	counts := outputCounts{exists: true, lists: m.TotalRulesets, rules: m.TotalRules}
	for _, entry := range m.Rulesets {
		if entry.Attribute == "" {
			counts.primaryLists++
			counts.primaryRules += entry.Rules
		}
	}
	return counts
}

func inspectPrevious(dir string) (outputCounts, error) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return outputCounts{}, nil
	}
	if err != nil {
		return outputCounts{}, err
	}
	if !info.IsDir() {
		return outputCounts{}, fmt.Errorf("output %q is not a directory", dir)
	}
	_, err = os.Lstat(filepath.Join(dir, manifestName))
	if err == nil {
		m, err := validateOutput(dir)
		return countOutput(m), err
	}
	if !os.IsNotExist(err) {
		return outputCounts{}, err
	}
	// The original generator published flat .list files without a manifest.
	files, err := os.ReadDir(dir)
	if err != nil {
		return outputCounts{}, err
	}
	counts := outputCounts{exists: true}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".list")
		if !ok || !validName(name, "-!") || !f.Type().IsRegular() {
			return outputCounts{}, fmt.Errorf("unexpected entry %q in legacy output", f.Name())
		}
		body, err := readFile(filepath.Join(dir, f.Name()), maxSourceBytes)
		if err != nil {
			return outputCounts{}, err
		}
		rules, _, err := inspectRules(body)
		if err != nil {
			return outputCounts{}, fmt.Errorf("%s: %w", f.Name(), err)
		}
		counts.lists++
		counts.rules += len(rules)
	}
	counts.primaryLists, counts.primaryRules = counts.lists, counts.rules
	return counts, nil
}

func checkReduction(before, after outputCounts, maxDrop float64) error {
	for _, c := range []struct {
		label         string
		before, after int
	}{
		{"total rulesets", before.lists, after.lists},
		{"total rules", before.rules, after.rules},
		{"primary rulesets", before.primaryLists, after.primaryLists},
		{"primary rules", before.primaryRules, after.primaryRules},
	} {
		if c.before > c.after && float64(c.before-c.after)*100 > maxDrop*float64(c.before) {
			return fmt.Errorf("%s fell from %d to %d (%.1f%%, limit %g%%); use --allow-large-drop after reviewing the upstream change",
				c.label, c.before, c.after, float64(c.before-c.after)*100/float64(c.before), maxDrop)
		}
	}
	return nil
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

const fixture = `lists:
  - name: "category-ads-all"
    length: 1
    rules:
      - "full:ads.vk.com:@ads"
  - name: "apple-music"
    length: 4
    rules:
      - "full:music.apple.com:@cn"
      - "domain:music.apple.com"
      - "full:amp-api.music.apple.com:@cn"
      - "full:other.example"
  - name: "google"
    length: 10
    rules:
      - "full:google-analytics.com:@ads"
      - "domain:google-analytics.com"
      - "full:doubleclick.net:@ads"
      - "domain:doubleclick.net:@ads"
      - "domain:doubleclick.net:@ads"
      - "domain:Google.COM"
      - "keyword:API.Google.COM:@ads,@cn,@ads"
      - 'regexp:(?:^|\.)Ad[0-9]+\.google\.com$:@ads'
      - "domain:also.example:@!cn"
      - "domain:untagged.example"
  - name: "geolocation-!cn"
    length: 2
    rules:
      - "domain:outside.example:@!cn"
      - 'regexp:^unsafe[0-9]+\.example$:@cn'
  - name: "regexp-only"
    length: 1
    rules:
      - 'regexp:^ads[0-9]+\.example$'
`

func localInfo(data string) provenance {
	return provenance{Source: "local", SHA256: digest([]byte(data))}
}

func mustParse(t *testing.T, data string) []sourceList {
	t.Helper()
	lists, err := parseSource([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return lists
}

func assertFile(t *testing.T, dir, path, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, err = %v; want %q", path, got, err, want)
	}
}

func TestParseSource(t *testing.T) {
	lists := mustParse(t, fixture)
	if len(lists) != 5 || lists[2].name != "geolocation-!cn" {
		t.Fatalf("unexpected lists: %+v", lists)
	}
	tests := []struct {
		index int
		want  taggedRule
	}{
		{0, taggedRule{rule{exact, "google-analytics.com"}, []string{"ads"}}},
		{5, taggedRule{rule{suffix, "google.com"}, nil}},
		{6, taggedRule{rule{keyword, "API.Google.COM"}, []string{"ads", "cn"}}},
		{7, taggedRule{rule{regex, `(?:^|\.)Ad[0-9]+\.google\.com$`}, []string{"ads"}}},
		{8, taggedRule{rule{suffix, "also.example"}, []string{"!cn"}}},
	}
	for _, tt := range tests {
		if got := lists[3].rules[tt.index]; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("rule %d = %+v, want %+v", tt.index, got, tt.want)
		}
	}
}

func TestInvalidSource(t *testing.T) {
	one := func(name, value string) string {
		return fmt.Sprintf("lists:\n  - name: %q\n    length: 1\n    rules: [%q]\n", name, value)
	}
	inputs := map[string]string{
		"empty":                   "",
		"empty lists":             "lists: []",
		"empty list":              "lists: [{name: test, length: 0, rules: []}]",
		"bad YAML":                "lists: [!",
		"trailing YAML":           fixture + "\n---\nnull",
		"unknown key":             "lists: [{name: test, length: 1, rules: ['full:a'], extra: true}]",
		"duplicate key":           "lists: [{name: test, name: other, length: 1, rules: ['full:a']}]",
		"duplicate name":          "lists: [{name: test, length: 1, rules: ['full:a']}, {name: test, length: 1, rules: ['full:b']}]",
		"non-string name":         "lists: [{name: 115, length: 1, rules: ['full:a']}]",
		"missing length":          "lists: [{name: test, rules: ['full:a']}]",
		"wrong length":            "lists: [{name: test, length: 2, rules: ['full:a']}]",
		"null rule":               "lists: [{name: test, length: 1, rules: [null]}]",
		"invalid type":            one("test", "include:google"),
		"missing type":            one("test", "google.com"),
		"empty value":             one("test", "full:"),
		"empty label":             one("test", "full:example..org"),
		"bad label":               one("test", "full:-example.org"),
		"unicode normalization":   one("test", "domain:K.example"),
		"oversized label":         one("test", "domain:"+strings.Repeat("x", 64)+".org"),
		"trailing root dot":       one("test", "domain:example.org."),
		"bad keyword":             one("test", "keyword:one,two"),
		"bad regex":               one("test", "regexp:["),
		"unparsed attribute":      one("test", "domain:example.org @cn"),
		"empty attribute":         one("test", "domain:example.org:@"),
		"incomplete attribute":    one("test", "domain:example.org:@cn,ads"),
		"negative include filter": one("test", "domain:example.org:@-cn"),
		"unsafe attribute":        one("test", "domain:example.org:@../cn"),
		"attribute device name":   one("test", "domain:example.org:@nul"),
		"traversal":               one("../test", "full:a"),
		"slash":                   one("test/another", "full:a"),
		"backslash":               one(`test\another`, "full:a"),
		"dot component":           one(".", "full:a"),
		"percent escape":          one("test%2fother", "full:a"),
		"absolute path":           one("/test", "full:a"),
		"device path":             one("com1", "full:a"),
		"case collision":          one("Test", "full:a"),
		"oversized filename":      one(strings.Repeat("x", 251), "full:a"),
	}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			if _, err := parseSource([]byte(input)); err == nil {
				t.Fatal("invalid source accepted")
			}
		})
	}
}

func TestOptimize(t *testing.T) {
	input := []rule{
		{exact, "example.com"}, {suffix, "example.com"}, {suffix, "example.com"},
		{exact, "a.example.com"}, {suffix, "b.example.com"}, {exact, "badexample.com"},
		{exact, "host.example.org"}, {suffix, "sub.host.example.org"},
		{keyword, "example.com"}, {keyword, "a.example.com"}, {keyword, "example.com"},
		{keyword, "badexample.com"},
	}
	want := []rule{
		{keyword, "a.example.com"}, {exact, "badexample.com"}, {keyword, "badexample.com"},
		{keyword, "example.com"}, {suffix, "example.com"}, {exact, "host.example.org"},
		{suffix, "sub.host.example.org"},
	}
	if got := optimize(input); !slices.Equal(got, want) {
		t.Fatalf("optimize = %v, want %v", got, want)
	}
	slices.Reverse(input)
	if got := optimize(input); !slices.Equal(got, want) {
		t.Fatalf("reverse input optimize = %v, want %v", got, want)
	}
}

func TestOptimizePreservesMatches(t *testing.T) {
	rng := rand.New(rand.NewSource(27))
	values := []string{"org", "a.org", "b.a.org", "badexample.com", "example.com", "x.example.com", "one", "o"}
	hosts := slices.Clone(values)
	for _, domain := range values {
		hosts = append(hosts, "probe."+domain, "unrelated"+domain)
	}
	match := func(rules []rule, host string) bool {
		for _, r := range rules {
			if r.kind == exact && host == r.value ||
				r.kind == suffix && (host == r.value || strings.HasSuffix(host, "."+r.value)) ||
				r.kind == keyword && strings.Contains(host, r.value) {
				return true
			}
		}
		return false
	}
	kinds := []ruleType{exact, suffix, keyword}
	for range 200 {
		var input []rule
		for range rng.Intn(len(values) * len(kinds)) {
			input = append(input, rule{kinds[rng.Intn(len(kinds))], values[rng.Intn(len(values))]})
		}
		output := optimize(input)
		for _, host := range hosts {
			if match(input, host) != match(output, host) {
				t.Fatalf("optimization changed match for %q: %v -> %v", host, input, output)
			}
		}
	}
}

func TestGenerateRegressionAndManifest(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "first")
	lists := mustParse(t, fixture)
	info := localInfo(fixture)
	m, err := generate(dir, info, lists, 20, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture is a resolved release snapshot. ads.vk.com comes from
	// a selective include of mailru-group, which itself includes vk.
	assertFile(t, dir, "category-ads-all.list", "DOMAIN,ads.vk.com\n")
	assertFile(t, dir, "apple-music.list", "DOMAIN-SUFFIX,music.apple.com\nDOMAIN,other.example\n")
	assertFile(t, dir, "attributes/apple-music/cn.list", "DOMAIN,amp-api.music.apple.com\nDOMAIN,music.apple.com\n")
	assertFile(t, dir, "google.list", "DOMAIN-KEYWORD,API.Google.COM\nDOMAIN-SUFFIX,also.example\nDOMAIN-SUFFIX,doubleclick.net\nDOMAIN-SUFFIX,google-analytics.com\nDOMAIN-SUFFIX,google.com\nDOMAIN-SUFFIX,untagged.example\n")
	assertFile(t, dir, "attributes/google/ads.list", "DOMAIN-KEYWORD,API.Google.COM\nDOMAIN-SUFFIX,doubleclick.net\nDOMAIN,google-analytics.com\n")
	assertFile(t, dir, "attributes/google/!cn.list", "DOMAIN-SUFFIX,also.example\n")
	assertFile(t, dir, "attributes/geolocation-!cn/!cn.list", "DOMAIN-SUFFIX,outside.example\n")
	for _, path := range []string{"attributes/geolocation-!cn/cn.list", "regexp-only.list"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Fatalf("unexpected output for %q: %v", path, err)
		}
	}
	if m.SchemaVersion != 1 || m.Upstream != info || m.TotalRulesets != 10 ||
		m.TotalRules != 19 || m.TotalSkippedRegex != 5 || m.TotalRedundantRules != 7 ||
		len(m.OmittedRulesets) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	i := slices.IndexFunc(m.Rulesets, func(r ruleset) bool { return r.Path == "attributes/google/ads.list" })
	entry := m.Rulesets[i]
	if entry.listID != (listID{"google", "ads"}) || entry.RuleCounts != (ruleCounts{1, 1, 1}) || entry.SkippedRegex != 1 {
		t.Fatalf("unexpected attribute manifest entry: %+v", entry)
	}
	body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(entry.Path)))
	if err != nil || len(body) != entry.Bytes || digest(body) != entry.SHA256 {
		t.Fatalf("manifest checksum or size mismatch for %q, read error %v", entry.Path, err)
	}
	validated, err := validateOutput(dir)
	if err != nil || !reflect.DeepEqual(m, validated) {
		t.Fatalf("validateOutput error: %v", err)
	}

	slices.Reverse(lists)
	for _, list := range lists {
		slices.Reverse(list.rules)
	}
	second := filepath.Join(root, "second")
	if _, err := generate(second, info, lists, 20, false, nil); err != nil {
		t.Fatal(err)
	}
	want := snapshot(t, dir)
	if got := snapshot(t, second); !reflect.DeepEqual(got, want) {
		t.Fatal("reordered input changed generated bytes")
	}
	if _, err := generate(dir, info, lists, 0, false, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot(t, dir), want) {
		t.Fatal("repeated generation changed generated bytes")
	}
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestValidateCorruption(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		body  string
		match string
	}{
		{"missing ruleset", "google.list", "", "rulesets are missing"},
		{"changed ruleset", "google.list", "DOMAIN,corrupted.example\n", "checksum mismatch"},
		{"extra file", "untracked.list", "DOMAIN,untracked.example\n", "unexpected output entry"},
		{"bad manifest", manifestName, "{}", "invalid manifest schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "output")
			if _, err := generate(dir, localInfo(fixture), mustParse(t, fixture), 20, false, nil); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, tc.path)
			if tc.body == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(tc.body), 0644); err != nil {
				t.Fatal(err)
			}
			if _, err := validateOutput(dir); err == nil || !strings.Contains(err.Error(), tc.match) {
				t.Fatalf("expected %q, got %v", tc.match, err)
			}
		})
	}
}

func TestSafeGeneration(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "output")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	legacy := "DOMAIN,legacy.example\nDOMAIN,old.example\n"
	if err := os.WriteFile(filepath.Join(dir, "legacy.list"), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]string{
		"bad source": "lists: []",
		"regex only": "lists: [{name: test, length: 1, rules: ['regexp:^a\\.org$']}]",
		"large drop": "lists: [{name: test, length: 1, rules: ['full:a.org']}]",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(root, "local.yml")
			if err := os.WriteFile(path, []byte(input), 0644); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"--source", path, "--output", dir}, io.Discard, io.Discard); err == nil {
				t.Fatal("expected a critical generation error")
			}
			assertFile(t, dir, "legacy.list", legacy)
			unexpected, err := filepath.Glob(filepath.Join(root, ".output-stage-*"))
			if err != nil || len(unexpected) != 0 {
				t.Fatalf("staging files left behind: %v, %v", unexpected, err)
			}
			if _, err := os.Stat(dir + ".lock"); !os.IsNotExist(err) {
				t.Fatalf("lock left behind: %v", err)
			}
		})
	}
	const small = "lists: [{name: test, length: 1, rules: ['full:a.org']}]"
	if _, err := generate(dir, localInfo(small), mustParse(t, small), 20, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "legacy.list")); !os.IsNotExist(err) {
		t.Fatalf("stale ruleset after successful generation: %v", err)
	}
	assertFile(t, dir, "test.list", "DOMAIN,a.org\n")
}

func TestOutputProtection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "user.txt")
	if err := os.WriteFile(path, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := generate(dir, localInfo(fixture), mustParse(t, fixture), 20, true, nil); err == nil {
		t.Fatal("expected unrecognized output directory to be rejected")
	}
	assertFile(t, dir, "user.txt", "keep me")
	before := outputCounts{exists: true, lists: 10, rules: 100, primaryLists: 8, primaryRules: 80}
	after := outputCounts{exists: true, lists: 20, rules: 200, primaryLists: 8, primaryRules: 60}
	if err := checkReduction(before, after, 20); err == nil || !strings.Contains(err.Error(), "primary rules") {
		t.Fatalf("attribute rules masked a primary rules reduction: %v", err)
	}
}

func TestReplaceOutputRestoresPrevious(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "output")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.list"), []byte("DOMAIN,old.example\n"), 0644); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "previous")
	keep, err := replaceOutput(dir, filepath.Join(root, "missing"), backup, true)
	if err == nil || keep {
		t.Fatalf("replaceOutput = %v, %v; want a rolled-back failure", keep, err)
	}
	assertFile(t, dir, "test.list", "DOMAIN,old.example\n")
}

func TestVerifyChecksum(t *testing.T) {
	body := []byte(fixture)
	checksum := digest(body)
	if got, err := verifyChecksum(body, []byte(checksum+"  "+assetName+"\n")); err != nil || got != checksum {
		t.Fatalf("verifyChecksum = %q, %v", got, err)
	}
	for _, bad := range []string{
		"",
		"wrong  " + assetName,
		checksum,
		checksum + "  other.yml",
		checksum + "  " + assetName + "\n" + checksum + "  other.yml",
		digest([]byte("other body")) + "  " + assetName,
	} {
		if _, err := verifyChecksum(body, []byte(bad)); err == nil {
			t.Errorf("accepted checksum %q", bad)
		}
	}
}

func TestFetchSource(t *testing.T) {
	const tag = "20261225104325"
	body := []byte(fixture)
	for _, mode := range []string{"latest", "pinned", "wrong tag", "bad checksum", "retry", "missing"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			assetPath := upstreamRepo + "/releases/download/" + tag + "/" + assetName
			releasePath := "/repos" + upstreamRepo + "/releases/latest"
			release := ""
			if mode == "pinned" || mode == "wrong tag" {
				release = tag
				releasePath = "/repos" + upstreamRepo + "/releases/tags/" + tag
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				paths = append(paths, r.URL.Path)
				switch r.URL.Path {
				case releasePath:
					served := tag
					if mode == "wrong tag" {
						served = "some-other-tag"
					}
					if err := json.NewEncoder(w).Encode(map[string]string{"tag_name": served}); err != nil {
						t.Error(err)
					}
				case assetPath + ".sha256sum":
					data := body
					if mode == "bad checksum" {
						data = []byte("other content")
					}
					fmt.Fprintf(w, "%s  %s\n", digest(data), assetName)
				case assetPath:
					if mode == "missing" {
						http.NotFound(w, r)
						return
					}
					if mode == "retry" && len(paths) == 3 {
						http.Error(w, "try again", http.StatusServiceUnavailable)
						return
					}
					w.Write(body)
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			got, info, err := fetchSource(context.Background(), server.Client(), server.URL, server.URL, release)
			server.Close()
			mu.Lock()
			defer mu.Unlock()
			if mode == "wrong tag" {
				if err == nil || !slices.Equal(paths, []string{releasePath}) {
					t.Fatalf("unexpected result for wrong tag: %v, requests %v", err, paths)
				}
				return
			}
			wantPaths := []string{releasePath, assetPath + ".sha256sum", assetPath}
			if mode == "retry" {
				wantPaths = append(wantPaths, assetPath)
			}
			if !slices.Equal(paths, wantPaths) {
				t.Fatalf("requests = %v, want %v", paths, wantPaths)
			}
			if mode == "bad checksum" || mode == "missing" {
				if err == nil || len(got) > 0 {
					t.Fatalf("expected fetch failure, got %v", err)
				}
			} else if err != nil || !bytes.Equal(got, body) || info != (provenance{"v2fly-release", tag, digest(body)}) {
				t.Fatalf("fetchSource returned %v, %v", info, err)
			}
		})
	}
}

func TestReadBounded(t *testing.T) {
	if _, err := readBounded(strings.NewReader("four"), 3); err == nil {
		t.Fatal("accepted content beyond the limit")
	}
	if data, err := readBounded(strings.NewReader("four"), 4); err != nil || string(data) != "four" {
		t.Fatalf("read at limit = %q, %v", data, err)
	}
}

func BenchmarkOptimize(b *testing.B) {
	input := []rule{{suffix, "example.org"}}
	for i := range 10000 {
		input = append(input, rule{exact, fmt.Sprintf("service%d.example.org", i)})
		input = append(input, rule{suffix, fmt.Sprintf("service%d.example.com", i)})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		optimize(input)
	}
}

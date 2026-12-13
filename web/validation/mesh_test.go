package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func message(rep Report, check string) string {
	for _, r := range rep.Verdict.Results {
		if r.Check == check {
			return r.Message
		}
	}
	return ""
}

func severities(rep Report) map[string]Severity {
	out := map[string]Severity{}
	for _, r := range rep.Verdict.Results {
		out[r.Check] = r.Severity
	}
	return out
}

func TestValid(t *testing.T) {
	rep, err := Validate(context.Background(), "  Jane.Doe+news@Example.COM ")
	require.NoError(t, err)
	assert.Equal(t, "valid", rep.Verdict.Status)
	require.Len(t, rep.Verdict.Results, len(checks), "one result per check")
	assert.Equal(t, Info, severities(rep)["plus_tag"])
	assert.Equal(t, "Jane.Doe+news@example.com, 25 characters", message(rep, "length"),
		"normalize trims and lowercases the domain only")
	assert.Equal(t, [][]string{
		{"normalize"},
		{"parse"},
		{"disposable", "domain_syntax", "length", "local_syntax", "plus_tag", "role", "tld", "typo"},
		{"aggregate"},
	}, rep.Trace, "all checks run in the same cycle")
}

func TestWarningsOnly(t *testing.T) {
	rep, err := Validate(context.Background(), "admin@gmial.com")
	require.NoError(t, err)
	assert.Equal(t, "valid with warnings", rep.Verdict.Status)
	s := severities(rep)
	assert.Equal(t, Warning, s["role"])
	assert.Equal(t, Warning, s["typo"])
	assert.Equal(t, Warning, rep.Verdict.Results[0].Severity, "worst first")
}

func TestParseFailureShortCircuits(t *testing.T) {
	for in, msg := range map[string]string{
		"":             "empty address",
		"   ":          "empty address",
		"not-an-email": `no "@"`,
		"@example.com": `nothing before "@"`,
		"bob@":         `nothing after "@"`,
	} {
		rep, err := Validate(context.Background(), in)
		require.NoError(t, err)
		assert.Equal(t, "invalid", rep.Verdict.Status, in)
		assert.Equal(t, []Result{{Check: "parse", Severity: Error, Message: msg}}, rep.Verdict.Results, in)
		assert.Equal(t, [][]string{{"normalize"}, {"parse"}, {"aggregate"}}, rep.Trace, "no check runs")
	}
}

// Every problem is reported at once: one failing rule does not stop the others.
func TestAllProblemsAtOnce(t *testing.T) {
	rep, err := Validate(context.Background(), ".bob..x@mailinator.c")
	require.NoError(t, err)
	assert.Equal(t, "invalid", rep.Verdict.Status)
	s := severities(rep)
	assert.Equal(t, Error, s["local_syntax"])
	assert.Equal(t, Error, s["tld"])
	assert.Equal(t, OK, s["disposable"], "mailinator.c is not mailinator.com")
}

func TestChecks(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name string
		run  func(address) (Severity, string)
		addr address
		want Severity
		msg  string
	}{
		{"length ok", checkLength, address{"a", "b.com"}, OK, "a@b.com, 7 characters"},
		{"local too long", checkLength, address{long(65), "b.com"}, Error, "local part has 65 characters, at most 64 allowed"},
		{"address too long", checkLength, address{long(60), long(200)}, Error, "261 characters, at most 254 allowed"},
		{"leading dot", checkLocalSyntax, address{".a", "b.com"}, Error, "starts with a dot"},
		{"trailing dot", checkLocalSyntax, address{"a.", "b.com"}, Error, "ends with a dot"},
		{"double dot", checkLocalSyntax, address{"a..b", "b.com"}, Error, "two dots in a row"},
		{"bad char", checkLocalSyntax, address{"a b", "b.com"}, Error, "character ' ' is not allowed"},
		{"quoted", checkLocalSyntax, address{`"a b"`, "b.com"}, Error, "quoted local parts are not supported"},
		{"atext", checkLocalSyntax, address{"a!#$%&'*+/=?^_`{|}~-b", "b.com"}, OK, "dot-atom"},
		{"one label", checkDomainSyntax, address{"a", "localhost"}, Error, "needs at least two labels, like example.com"},
		{"empty label", checkDomainSyntax, address{"a", "b..com"}, Error, "empty label"},
		{"hyphen", checkDomainSyntax, address{"a", "-b.com"}, Error, `label "-b" starts or ends with a hyphen`},
		{"underscore", checkDomainSyntax, address{"a", "b_c.com"}, Error, "character '_' is not allowed"},
		{"idn", checkDomainSyntax, address{"a", "пример.рф"}, Info, "internationalized domain name"},
		{"long label", checkDomainSyntax, address{"a", long(64) + ".com"}, Error, `label "` + long(64) + `" is longer than 63 characters`},
		{"short tld", checkTLD, address{"a", "b.c"}, Error, `top-level domain "c" is too short`},
		{"unknown tld", checkTLD, address{"a", "b.zz"}, Warning, `top-level domain "zz" is not on the list`},
		{"disposable", checkDisposable, address{"a", "yopmail.com"}, Error, "yopmail.com is a disposable mail service"},
		{"known provider", checkTypo, address{"a", "gmail.com"}, OK, "known provider"},
		{"typo", checkTypo, address{"a", "hotmial.com"}, Warning, "did you mean hotmail.com?"},
		{"no typo", checkTypo, address{"a", "example.com"}, OK, "no typo found"},
		{"other real domain", checkTypo, address{"a", "mail.com"}, OK, "no typo found"},
		{"role with tag", checkRole, address{"Support+x", "b.com"}, Warning, "support@ is a role account, not a person"},
		{"plus tag", checkPlusTag, address{"a+b", "b.com"}, Info, `plus tag "b"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sev, msg := tt.run(tt.addr)
			assert.Equal(t, tt.want, sev)
			assert.Equal(t, tt.msg, msg)
		})
	}
}

func TestDistance(t *testing.T) {
	assert.Equal(t, 0, distance("gmail.com", "gmail.com"))
	assert.Equal(t, 2, distance("gmial.com", "gmail.com"))
	assert.Equal(t, 3, distance("", "abc"))
}

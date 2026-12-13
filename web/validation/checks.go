package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func checkLength(a address) (Severity, string) {
	total := len(a.Local) + 1 + len(a.Domain)
	switch {
	case total > 254:
		return Error, fmt.Sprintf("%d characters, at most 254 allowed", total)
	case len(a.Local) > 64:
		return Error, fmt.Sprintf("local part has %d characters, at most 64 allowed", len(a.Local))
	}
	return OK, fmt.Sprintf("%s@%s, %d characters", a.Local, a.Domain, total)
}

// atext is RFC 5322's set of characters allowed in a dot-atom, besides letters and digits.
const atext = "!#$%&'*+/=?^_`{|}~-"

func checkLocalSyntax(a address) (Severity, string) {
	if strings.HasPrefix(a.Local, `"`) {
		return Error, "quoted local parts are not supported"
	}
	for i, part := range strings.Split(a.Local, ".") {
		if part == "" {
			switch {
			case i == 0:
				return Error, "starts with a dot"
			case strings.HasSuffix(a.Local, "."):
				return Error, "ends with a dot"
			default:
				return Error, "two dots in a row"
			}
		}
		for _, r := range part {
			if !isAlnum(r) && !strings.ContainsRune(atext, r) {
				return Error, fmt.Sprintf("character %q is not allowed", r)
			}
		}
	}
	return OK, "dot-atom"
}

func checkDomainSyntax(a address) (Severity, string) {
	labels := strings.Split(a.Domain, ".")
	if len(labels) < 2 {
		return Error, "needs at least two labels, like example.com"
	}
	idn := false
	for _, l := range labels {
		switch {
		case l == "":
			return Error, "empty label"
		case len(l) > 63:
			return Error, fmt.Sprintf("label %q is longer than 63 characters", l)
		case strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-"):
			return Error, fmt.Sprintf("label %q starts or ends with a hyphen", l)
		}
		for _, r := range l {
			switch {
			case r > unicode.MaxASCII && unicode.IsLetter(r):
				idn = true
			case !isAlnum(r) && r != '-':
				return Error, fmt.Sprintf("character %q is not allowed", r)
			}
		}
	}
	if idn {
		return Info, "internationalized domain name"
	}
	return OK, fmt.Sprintf("%d labels", len(labels))
}

// knownTLDs is a small allow-list, enough for a demo. A real one would be the IANA list.
var knownTLDs = []string{
	"am", "app", "ca", "co", "com", "de", "dev", "edu", "es", "eu", "fr", "gov",
	"io", "it", "jp", "net", "nl", "org", "ru", "uk", "us",
}

func checkTLD(a address) (Severity, string) {
	tld := a.Domain[strings.LastIndex(a.Domain, ".")+1:]
	switch {
	case utf8.RuneCountInString(tld) < 2:
		return Error, fmt.Sprintf("top-level domain %q is too short", tld)
	case !slices.Contains(knownTLDs, tld):
		return Warning, fmt.Sprintf("top-level domain %q is not on the list", tld)
	}
	return OK, "." + tld
}

var disposableDomains = []string{
	"10minutemail.com", "guerrillamail.com", "mailinator.com", "tempmail.com", "yopmail.com",
}

func checkDisposable(a address) (Severity, string) {
	if slices.Contains(disposableDomains, a.Domain) {
		return Error, a.Domain + " is a disposable mail service"
	}
	return OK, "not a disposable mail service"
}

var commonProviders = []string{"gmail.com", "hotmail.com", "icloud.com", "outlook.com", "yahoo.com", "ymail.com"}

func checkTypo(a address) (Severity, string) {
	for _, p := range commonProviders {
		if a.Domain == p {
			return OK, "known provider"
		}
	}
	for _, p := range commonProviders {
		// Same length and at most two letters off: catches swapped and mistyped
		// letters (gmial.com), not other real domains like mail.com.
		if d := distance(a.Domain, p); len(a.Domain) == len(p) && d > 0 && d <= 2 {
			return Warning, fmt.Sprintf("did you mean %s?", p)
		}
	}
	return OK, "no typo found"
}

var roleAccounts = []string{"admin", "info", "no-reply", "noreply", "postmaster", "root", "support", "webmaster"}

func checkRole(a address) (Severity, string) {
	base, _, _ := strings.Cut(strings.ToLower(a.Local), "+")
	if slices.Contains(roleAccounts, base) {
		return Warning, base + "@ is a role account, not a person"
	}
	return OK, "personal address"
}

func checkPlusTag(a address) (Severity, string) {
	if _, tag, ok := strings.Cut(a.Local, "+"); ok {
		return Info, fmt.Sprintf("plus tag %q", tag)
	}
	return OK, "no plus tag"
}

func isAlnum(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// distance is the Levenshtein distance between two strings, in runes.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

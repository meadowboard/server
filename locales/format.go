package locales

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// Format returns the message for key in the best language for the
// Accept-Language value, with its ICU MessageFormat arguments filled in.
//
// It supports the subset the server's catalogues use: simple arguments
// ({name}), and plural arguments ({n, plural, =0 {…} one {…} other {…}})
// with # for the number, using the CLDR plural rules of the language.
// Apostrophe quoting is not supported. Text that doesn't parse is
// returned as it is, so a broken translation never hides a message.
func (c *Catalog) Format(acceptLanguage, key string, args map[string]any) string {
	tag := c.match(acceptLanguage)
	msg, ok := c.messages[tag][key]
	if !ok {
		tag = c.fallback
		if msg, ok = c.messages[c.fallback][key]; !ok {
			return key
		}
	}
	out, err := formatICU(msg, tag, args)
	if err != nil {
		return msg
	}
	return out
}

// match returns the best catalogue language for an Accept-Language value.
func (c *Catalog) match(acceptLanguage string) language.Tag {
	if prefs, _, err := language.ParseAcceptLanguage(acceptLanguage); err == nil && len(prefs) > 0 {
		if _, idx, conf := c.matcher.Match(prefs...); conf != language.No {
			return c.tags[idx]
		}
	}
	return c.fallback
}

func formatICU(msg string, tag language.Tag, args map[string]any) (string, error) {
	var b strings.Builder
	if err := formatInto(&b, msg, tag, args, ""); err != nil {
		return "", err
	}
	return b.String(), nil
}

// formatInto writes msg with its arguments. number replaces # inside a
// plural branch.
func formatInto(b *strings.Builder, msg string, tag language.Tag, args map[string]any, number string) error {
	for i := 0; i < len(msg); {
		switch ch := msg[i]; ch {
		case '{':
			end, err := matchingBrace(msg, i)
			if err != nil {
				return err
			}
			if err := formatArg(b, msg[i+1:end], tag, args); err != nil {
				return err
			}
			i = end + 1
		case '}':
			return fmt.Errorf("locales: unbalanced } at %d", i)
		case '#':
			if number != "" {
				b.WriteString(number)
			} else {
				b.WriteByte(ch)
			}
			i++
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return nil
}

func matchingBrace(s string, open int) (int, error) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("locales: unbalanced { at %d", open)
}

func formatArg(b *strings.Builder, arg string, tag language.Tag, args map[string]any) error {
	name, rest, hasType := strings.Cut(arg, ",")
	name = strings.TrimSpace(name)
	v, ok := args[name]
	if !ok {
		return fmt.Errorf("locales: no value for %q", name)
	}
	if !hasType {
		fmt.Fprint(b, v)
		return nil
	}
	kind, cases, _ := strings.Cut(rest, ",")
	if strings.TrimSpace(kind) != "plural" {
		return fmt.Errorf("locales: argument type %q is not supported", strings.TrimSpace(kind))
	}
	n, ok := v.(int)
	if !ok {
		return fmt.Errorf("locales: %q must be an int for plural", name)
	}
	branches, err := pluralBranches(cases)
	if err != nil {
		return err
	}
	branch, ok := branches["="+strconv.Itoa(n)]
	if !ok {
		branch, ok = branches[pluralCategory(tag, n)]
	}
	if !ok {
		if branch, ok = branches["other"]; !ok {
			return fmt.Errorf("locales: plural %q has no other", name)
		}
	}
	return formatInto(b, branch, tag, args, strconv.Itoa(n))
}

// pluralBranches parses "one {…} other {…}".
func pluralBranches(s string) (map[string]string, error) {
	out := map[string]string{}
	for i := 0; i < len(s); {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			break
		}
		start := i
		for i < len(s) && s[i] != '{' && !isSpace(s[i]) {
			i++
		}
		selector := s[start:i]
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) || s[i] != '{' || selector == "" {
			return nil, fmt.Errorf("locales: malformed plural near %q", s[start:])
		}
		end, err := matchingBrace(s, i)
		if err != nil {
			return nil, err
		}
		out[selector] = s[i+1 : end]
		i = end + 1
	}
	return out, nil
}

func isSpace(c byte) bool { return c == ' ' || c == '\n' || c == '\t' }

func pluralCategory(tag language.Tag, n int) string {
	if n < 0 {
		n = -n
	}
	switch plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0) {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	}
	return "other"
}

// checkICU reports whether a message parses, without argument values.
func checkICU(msg string) error {
	for i := 0; i < len(msg); i++ {
		if msg[i] == '}' {
			return fmt.Errorf("locales: unbalanced } at %d", i)
		}
		if msg[i] != '{' {
			continue
		}
		end, err := matchingBrace(msg, i)
		if err != nil {
			return err
		}
		if _, rest, ok := strings.Cut(msg[i+1:end], ","); ok {
			kind, cases, _ := strings.Cut(rest, ",")
			switch strings.TrimSpace(kind) {
			case "plural":
				branches, err := pluralBranches(cases)
				if err != nil {
					return err
				}
				if _, ok := branches["other"]; !ok {
					return fmt.Errorf("locales: plural without other")
				}
			case "date", "number", "select", "time":
				// Formatted by clients; the server doesn't need them yet.
			default:
				return fmt.Errorf("locales: unknown argument type %q", kind)
			}
		}
		i = end
	}
	return nil
}

// Locale returns the catalogue locale that best matches an
// Accept-Language value, such as "cs", or the fallback locale.
func (c *Catalog) Locale(acceptLanguage string) string {
	return c.match(acceptLanguage).String()
}

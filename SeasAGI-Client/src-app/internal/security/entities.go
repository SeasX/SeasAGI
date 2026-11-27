package security

import (
	"regexp"
	"sort"
	"strings"
)

// EntityRulesVersion identifies the entity-rule set. It is part of the detection
// cache key so that a rule change invalidates previously cached detections.
const EntityRulesVersion = "mag5-entities-v1"

// Entity labels for explainable detections.
const (
	LabelCreditCard = "credit_card"
	LabelPhoneCN    = "phone_cn"
	LabelIDCN       = "id_cn"
)

// Entity is a single explainable detection. Start/End are byte offsets into the
// original input (End is exclusive); Replacement is the masked text that may be
// substituted for the matched span.
type Entity struct {
	Label       string `json:"label"`
	Start       int    `json:"start"`
	End         int    `json:"end"`
	Replacement string `json:"replacement"`
}

// Candidate regexes. These only narrow the search space; every candidate that
// passes the regex is still validated by an explainable rule below.
var (
	// up to 19 digits with optional single space/dash separators.
	cardCandidateRe = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)
	// mainland China mobile number.
	phoneCNRe = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	// 18-digit resident ID: region(6) + year(4) + month(2) + day(2) + seq(3) + checksum(1).
	idCNRe = regexp.MustCompile(`\b[1-9]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`)
)

// DetectEntities scans the input and returns non-overlapping entities sorted by
// position. Detection is rule-based and dependency-free.
func DetectEntities(input string) []Entity {
	if input == "" {
		return nil
	}

	candidates := make([]Entity, 0, 4)
	candidates = append(candidates, detectCreditCards(input)...)
	candidates = append(candidates, detectPhoneCN(input)...)
	candidates = append(candidates, detectIDCN(input)...)

	return resolveOverlaps(candidates)
}

func detectCreditCards(input string) []Entity {
	var out []Entity
	for _, loc := range cardCandidateRe.FindAllStringIndex(input, -1) {
		match := input[loc[0]:loc[1]]
		if !luhnValid(digitsOnly(match)) {
			continue
		}
		out = append(out, Entity{
			Label:       LabelCreditCard,
			Start:       loc[0],
			End:         loc[1],
			Replacement: maskedReplacement(LabelCreditCard, match),
		})
	}
	return out
}

func detectPhoneCN(input string) []Entity {
	var out []Entity
	for _, loc := range phoneCNRe.FindAllStringIndex(input, -1) {
		match := input[loc[0]:loc[1]]
		out = append(out, Entity{
			Label:       LabelPhoneCN,
			Start:       loc[0],
			End:         loc[1],
			Replacement: maskedReplacement(LabelPhoneCN, match),
		})
	}
	return out
}

func detectIDCN(input string) []Entity {
	var out []Entity
	for _, loc := range idCNRe.FindAllStringIndex(input, -1) {
		match := input[loc[0]:loc[1]]
		if !idCNChecksumValid(match) {
			continue
		}
		out = append(out, Entity{
			Label:       LabelIDCN,
			Start:       loc[0],
			End:         loc[1],
			Replacement: maskedReplacement(LabelIDCN, match),
		})
	}
	return out
}

// idWeights and idCheckCodes implement the GB 11643-1999 modulus-11 checksum.
var (
	idWeights    = []int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	idCheckCodes = []byte{'1', '0', 'X', '9', '8', '7', '6', '5', '4', '3', '2'}
	idCNLength   = 18
)

// idCNChecksumValid verifies the resident ID checksum (the 18th character may be
// an upper- or lower-case X).
func idCNChecksumValid(s string) bool {
	if len(s) != idCNLength {
		return false
	}
	sum := 0
	for i := 0; i < idCNLength-1; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
		sum += int(c-'0') * idWeights[i]
	}
	last := s[idCNLength-1]
	if last == 'x' {
		last = 'X'
	}
	return last == idCheckCodes[sum%11]
}

// luhnValid reports whether the digit string satisfies the Luhn checksum. It
// additionally rejects all-zero and all-identical strings, which trivially pass
// the checksum but are not plausible card numbers.
func luhnValid(digits string) bool {
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	if digits[0] == '0' {
		return false
	}
	allSame := true
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		c := digits[i]
		if c < '0' || c > '9' {
			return false
		}
		if c != digits[0] {
			allSame = false
		}
		d := int(c - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	if allSame {
		return false
	}
	return sum%10 == 0
}

func digitsOnly(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// maskedReplacement builds an explainable, partially-masked replacement text.
// It never contains the full original value.
func maskedReplacement(label, value string) string {
	switch label {
	case LabelCreditCard:
		digits := digitsOnly(value)
		if len(digits) < 4 {
			return "[CREDIT_CARD]"
		}
		return "[CREDIT_CARD:****" + digits[len(digits)-4:] + "]"
	case LabelPhoneCN:
		if len(value) < 7 {
			return "[PHONE]"
		}
		return "[PHONE:" + value[:3] + "****" + value[len(value)-4:] + "]"
	case LabelIDCN:
		if len(value) < 8 {
			return "[ID]"
		}
		return "[ID:" + value[:4] + strings.Repeat("*", len(value)-8) + value[len(value)-4:] + "]"
	default:
		return "[REDACTED]"
	}
}

// entityPriority breaks ties between candidates covering the same span; a lower
// number wins.
func entityPriority(label string) int {
	switch label {
	case LabelIDCN:
		return 0
	case LabelCreditCard:
		return 1
	case LabelPhoneCN:
		return 2
	default:
		return 3
	}
}

// resolveOverlaps sorts candidates by position (longer and higher-priority
// first) and drops any candidate that overlaps an already accepted span.
func resolveOverlaps(candidates []Entity) []Entity {
	if len(candidates) == 0 {
		return nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Start != candidates[j].Start {
			return candidates[i].Start < candidates[j].Start
		}
		li, lj := candidates[i].End-candidates[i].Start, candidates[j].End-candidates[j].Start
		if li != lj {
			return li > lj
		}
		return entityPriority(candidates[i].Label) < entityPriority(candidates[j].Label)
	})
	out := make([]Entity, 0, len(candidates))
	lastEnd := -1
	for _, c := range candidates {
		if c.Start < lastEnd {
			continue
		}
		out = append(out, c)
		lastEnd = c.End
	}
	return out
}

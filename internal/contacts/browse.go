// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NameFormat controls how the Contacts workspace displays and sorts names.
type NameFormat string

const (
	NameAsSaved NameFormat = "saved"
	FirstLast   NameFormat = "first-last"
	LastFirst   NameFormat = "last-first"
	LastComma   NameFormat = "last-comma-first"
)

func ValidNameFormat(f NameFormat) bool {
	return f == NameAsSaved || f == FirstLast || f == LastFirst || f == LastComma
}

func (c Contact) DisplayName(format NameFormat) string {
	if format == NameAsSaved || !ValidNameFormat(format) || (c.GivenName == "" && c.FamilyName == "") {
		return c.Name
	}
	if c.GivenName == "" || c.FamilyName == "" {
		return c.GivenName + c.FamilyName
	}
	switch format {
	case LastFirst:
		return c.FamilyName + " " + c.GivenName
	case LastComma:
		return c.FamilyName + ", " + c.GivenName
	default:
		return c.GivenName + " " + c.FamilyName
	}
}

type DirectoryEntry struct {
	Contact
	DisplayName string
	Letter      string
	sortKey     string
}

type DirectoryPage struct {
	Entries       []DirectoryEntry
	LetterOffsets map[string]int
	HasNext       bool
	Version       string // Lets clients join chunks only when the filtered directory is unchanged.
}

const DirectoryLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ#"

// Directory returns one sorted page and the first row for each letter across
// the full result. A nil bookIDs slice includes all books. Only list fields
// are read here; raw vCards stay in storage.
func (s *Service) Directory(ctx context.Context, bookIDs []int64, query string, format NameFormat, offset, limit int) (DirectoryPage, error) {
	if bookIDs != nil && len(bookIDs) == 0 {
		return DirectoryPage{}, nil
	}
	search := newDirectorySearch(query)
	statement := `SELECT id, book_id, uid, name, revision,
		COALESCE(json_extract(fields, '$.given_name'), ''), COALESCE(json_extract(fields, '$.family_name'), ''),
		COALESCE(json_extract(fields, '$.organization'), ''),
		COALESCE(json_extract(fields, '$.emails[0]'), ''), COALESCE(json_extract(fields, '$.phones[0]'), ''),
		CASE WHEN ? <> '' THEN search_key ELSE '' END,
		CASE WHEN ? <> '' THEN COALESCE(json_extract(fields, '$.phones'), '[]') ELSE '' END
		FROM contacts`
	args := []any{query, search.digits}
	if bookIDs != nil {
		bookIDsJSON, _ := json.Marshal(bookIDs)
		statement += ` WHERE book_id IN (SELECT value FROM json_each(?))`
		args = append(args, string(bookIDsJSON))
	}
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return DirectoryPage{}, err
	}
	defer func() { _ = rows.Close() }()
	var matches []DirectoryEntry
	for rows.Next() {
		var entry DirectoryEntry
		var email, phone, key, phoneList string
		if err := rows.Scan(&entry.ID, &entry.BookID, &entry.UID, &entry.Name, &entry.Revision, &entry.GivenName,
			&entry.FamilyName, &entry.Organization, &email, &phone, &key, &phoneList); err != nil {
			return DirectoryPage{}, err
		}
		if !search.matches(entry.Contact, email, phoneList, key) {
			continue
		}
		if email != "" {
			entry.Emails = []string{email}
		}
		if phone != "" {
			entry.Phones = []string{phone}
		}
		entry.DisplayName = entry.Contact.DisplayName(format)
		entry.sortKey = foldContactText(entry.DisplayName)
		entry.Letter = "#"
		if entry.sortKey != "" && entry.sortKey[0] >= 'a' && entry.sortKey[0] <= 'z' {
			entry.Letter = strings.ToUpper(entry.sortKey[:1])
		}
		matches = append(matches, entry)
	}
	if err := rows.Err(); err != nil {
		return DirectoryPage{}, err
	}
	slices.SortFunc(matches, func(a, b DirectoryEntry) int {
		if order := cmp.Compare(strings.Index(DirectoryLetters, a.Letter), strings.Index(DirectoryLetters, b.Letter)); order != 0 {
			return order
		}
		if order := strings.Compare(a.sortKey, b.sortKey); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	result := DirectoryPage{LetterOffsets: make(map[string]int, 27)}
	version := fnv.New64a()
	_, _ = version.Write([]byte(format))
	var identity [2 * binary.MaxVarintLen64]byte
	for i, row := range matches {
		encoded := binary.AppendVarint(identity[:0], row.ID)
		encoded = binary.AppendVarint(encoded, row.Revision)
		_, _ = version.Write(encoded)
		if i == 0 || row.Letter != matches[i-1].Letter {
			result.LetterOffsets[row.Letter] = i
		}
	}
	start := min(max(offset, 0), len(matches))
	end := start + min(max(limit, 1), len(matches)-start)
	result.Entries = matches[start:end]
	result.HasNext = end < len(matches)
	result.Version = strconv.FormatUint(version.Sum64(), 16)
	return result, nil
}

func foldContactText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(value))
}

func contactWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

type directorySearch struct {
	full   string
	terms  []string
	digits string
}

func newDirectorySearch(raw string) directorySearch {
	full := foldContactText(raw)
	s := directorySearch{full: full, terms: contactWords(full)}
	if digits := contactDigits(full); len(digits) >= 3 && strings.Join(s.terms, "") == digits {
		s.digits = digits
	}
	return s
}

func contactDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func (s directorySearch) matches(c Contact, email, phoneList, key string) bool {
	if s.full == "" {
		return true
	}
	key = foldContactText(key)
	if strings.Contains(key, s.full) {
		return true
	}
	if len(s.terms) == 0 {
		return false
	}
	if s.digits != "" {
		var phones []string
		if json.Unmarshal([]byte(phoneList), &phones) == nil && slices.ContainsFunc(phones, func(phone string) bool {
			return strings.Contains(contactDigits(phone), s.digits)
		}) {
			return true
		}
	}
	words := contactWords(foldContactText(strings.Join([]string{c.Name, c.GivenName, c.FamilyName, c.Organization, email}, " ")))
	for _, term := range s.terms {
		if !strings.Contains(key, term) && !slices.ContainsFunc(words, func(word string) bool { return fuzzyContactWord(term, word) }) {
			return false
		}
	}
	return true
}

// A single mistyped, omitted, repeated, or transposed character can still
// match a name prefix. Short and numeric terms require literal matches.
func fuzzyContactWord(term, word string) bool {
	query, candidate := []rune(term), []rune(word)
	if len(query) < 4 || len(candidate) < len(query)-1 || strings.ContainsFunc(term, unicode.IsNumber) {
		return false
	}
	i := 0
	for i < min(len(query), len(candidate)) && query[i] == candidate[i] {
		i++
	}
	if i == min(len(query), len(candidate)) {
		return true
	}
	queryTail, nameTail := string(query[i+1:]), string(candidate[i+1:])
	if strings.HasPrefix(nameTail, queryTail) || strings.HasPrefix(string(candidate[i:]), queryTail) || strings.HasPrefix(nameTail, string(query[i:])) {
		return true
	}
	return i+1 < min(len(query), len(candidate)) && query[i] == candidate[i+1] && query[i+1] == candidate[i] &&
		strings.HasPrefix(string(candidate[i+2:]), string(query[i+2:]))
}

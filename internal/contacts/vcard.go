// SPDX-License-Identifier: AGPL-3.0-only
package contacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/google/uuid"
)

const MaxVCardImportBytes = 4 << 20

func fromCard(card vcard.Card) Contact {
	c := Contact{
		UID:          strings.TrimSpace(card.Value(vcard.FieldUID)),
		Name:         strings.TrimSpace(card.PreferredValue(vcard.FieldFormattedName)),
		Organization: strings.SplitN(card.PreferredValue(vcard.FieldOrganization), ";", 2)[0],
		Title:        card.PreferredValue(vcard.FieldTitle),
		Nickname:     card.PreferredValue(vcard.FieldNickname),
		Website:      webAddress(card.PreferredValue(vcard.FieldURL)),
		Birthday:     card.PreferredValue(vcard.FieldBirthday),
		Note:         card.PreferredValue(vcard.FieldNote),
	}
	if name := card.Name(); name != nil {
		c.GivenName, c.FamilyName = name.GivenName, name.FamilyName
	}
	if adr := card.Address(); adr != nil {
		fields := []string{adr.StreetAddress, adr.ExtendedAddress, adr.Locality, adr.Region, adr.PostalCode, adr.Country, adr.PostOfficeBox}
		fields = slices.DeleteFunc(fields, func(value string) bool { return value == "" })
		c.Address = strings.Join(fields, "\n")
	}
	for _, email := range card.Values(vcard.FieldEmail) {
		addr, err := mail.ParseAddress(email)
		if err == nil && strings.Contains(addr.Address, "@") {
			c.Emails = append(c.Emails, addr.Address)
		}
	}
	for _, phone := range card.Values(vcard.FieldTelephone) {
		phone = strings.TrimSpace(phone)
		if phone != "" {
			c.Phones = append(c.Phones, strings.TrimPrefix(phone, "tel:"))
		}
	}
	if c.Name == "" {
		c.Name = strings.TrimSpace(c.GivenName + " " + c.FamilyName)
	}
	if c.Name == "" {
		c.Name = c.Organization
	}
	if c.Name == "" && len(c.Emails) > 0 {
		c.Name = c.Emails[0]
	}
	if c.Name == "" {
		c.Name = "Unnamed contact"
	}
	return c
}

func webAddress(value string) string {
	u, err := url.Parse(value)
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" {
		return value
	}
	return ""
}

func decodeCard(raw string) (vcard.Card, error) {
	return vcard.NewDecoder(strings.NewReader(raw)).Decode()
}

func encodeCard(card vcard.Card) (string, error) {
	var out bytes.Buffer
	err := vcard.NewEncoder(&out).Encode(card)
	return out.String(), err
}

func encodeEditedCard(c Contact, raw, version string) (string, error) {
	card := make(vcard.Card)
	var before Contact
	if raw != "" {
		var err error
		card, err = decodeCard(raw)
		if err != nil {
			return "", err
		}
		before = fromCard(card)
	}
	if card.Value(vcard.FieldVersion) == "" {
		card.SetValue(vcard.FieldVersion, version)
	}
	setPrimary(card, vcard.FieldUID, c.UID)
	for _, field := range []struct{ key, before, after string }{
		{vcard.FieldFormattedName, before.Name, c.Name},
		{vcard.FieldOrganization, before.Organization, c.Organization},
		{vcard.FieldTitle, before.Title, c.Title},
		{vcard.FieldNickname, before.Nickname, c.Nickname},
		{vcard.FieldURL, before.Website, c.Website},
		{vcard.FieldBirthday, before.Birthday, c.Birthday},
		{vcard.FieldNote, before.Note, c.Note},
	} {
		if field.before != field.after {
			setPrimary(card, field.key, field.after)
		}
	}
	if raw == "" || before.GivenName != c.GivenName || before.FamilyName != c.FamilyName {
		name := card.Name()
		if name == nil {
			name = new(vcard.Name)
		}
		name.GivenName, name.FamilyName = c.GivenName, c.FamilyName
		newName := make(vcard.Card)
		newName.SetName(name)
		setPrimary(card, vcard.FieldName, newName.Value(vcard.FieldName))
	}
	if before.Address != c.Address {
		address := make(vcard.Card)
		if c.Address != "" {
			address.SetAddress(&vcard.Address{StreetAddress: c.Address})
		}
		setPrimary(card, vcard.FieldAddress, address.Value(vcard.FieldAddress))
	}
	if !slices.Equal(before.Emails, c.Emails) {
		updateValues(card, vcard.FieldEmail, c.Emails)
	}
	if !slices.Equal(before.Phones, c.Phones) {
		updateValues(card, vcard.FieldTelephone, c.Phones)
	}
	card.SetRevision(time.Now())
	return encodeCard(card)
}

// setPrimary leaves other field variants and provider-specific parameters in place.
func setPrimary(card vcard.Card, key, value string) {
	preferred := card.Preferred(key)
	if preferred == nil {
		if value != "" {
			card.SetValue(key, value)
		}
		return
	}
	if value == "" {
		card[key] = slices.DeleteFunc(card[key], func(field *vcard.Field) bool { return field == preferred })
		return
	}
	preferred.Value = value
}

func updateValues(card vcard.Card, key string, values []string) {
	old := card[key]
	fields := make([]*vcard.Field, 0, len(values))
	for _, value := range values {
		index := slices.IndexFunc(old, func(f *vcard.Field) bool {
			return strings.EqualFold(strings.TrimPrefix(f.Value, "tel:"), value)
		})
		if index >= 0 {
			fields = append(fields, old[index])
			continue
		}
		field := &vcard.Field{Value: value}
		if key == vcard.FieldTelephone && card.Value(vcard.FieldVersion) == "4.0" {
			field.Params = vcard.Params{vcard.ParamValue: {"text"}}
		}
		fields = append(fields, field)
	}
	card[key] = fields
}

func (s *Service) ExportContact(ctx context.Context, id int64) (string, error) {
	r, err := s.record(ctx, id)
	if err != nil {
		return "", err
	}
	if r.raw != "" {
		return r.raw, nil
	}
	return encodeEditedCard(r.Contact, "", "3.0")
}

func (s *Service) Import(ctx context.Context, bookID int64, data io.Reader) (imported int, skipped int, err error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	book, err := s.contactDestination(ctx, bookID)
	if err != nil {
		return 0, 0, err
	}
	connection, err := s.connection(ctx, book.connectionID)
	if err != nil {
		return 0, 0, err
	}
	raw, err := io.ReadAll(io.LimitReader(data, MaxVCardImportBytes+1))
	if err != nil {
		return 0, 0, err
	}
	if len(raw) > MaxVCardImportBytes {
		return 0, 0, fmt.Errorf("%w: use a vCard file up to 4 MB", ErrInvalid)
	}
	dec := vcard.NewDecoder(bytes.NewReader(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))))
	var records []contactRecord
	for {
		card, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, 0, fmt.Errorf("%w: this file contains an unreadable vCard", ErrInvalid)
		}
		if len(records) == 5000 {
			return 0, 0, fmt.Errorf("%w: import up to 5,000 contacts at a time", ErrInvalid)
		}
		c := fromCard(card)
		if card.Value(vcard.FieldVersion) == "" || connection.googleAccount != "" {
			card.SetValue(vcard.FieldVersion, book.version)
		}
		if c.UID == "" {
			raw, err := encodeCard(card)
			if err != nil {
				return 0, 0, err
			}
			c.UID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(raw)).String()
			card.SetValue(vcard.FieldUID, c.UID)
		}
		c.BookID = book.ID
		raw, err := encodeCard(card)
		if err != nil {
			return 0, 0, err
		}
		// A supplied UID need not be safe to use as a URL path segment.
		pathID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(c.UID))
		href := strings.TrimRight(book.remotePath, "/") + "/" + pathID.String() + ".vcf"
		records = append(records, contactRecord{Contact: c, raw: raw, remotePath: href})
	}
	if len(records) == 0 {
		return 0, 0, fmt.Errorf("%w: choose a file containing at least one vCard", ErrInvalid)
	}

	for _, r := range records {
		var exists bool
		err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contacts WHERE book_id=? AND (uid=? OR import_uid=?))`,
			book.ID, r.UID, r.UID).Scan(&exists)
		if err != nil {
			return imported, skipped, err
		}
		if exists {
			skipped++
			continue
		}
		if _, err := s.saveRemote(ctx, book, r); err != nil {
			return imported, skipped, err
		}
		imported++
	}
	return imported, skipped, nil
}

func (s *Service) ExportLocalBook(ctx context.Context, id int64) (string, error) {
	book, err := s.book(ctx, id)
	if err != nil {
		return "", err
	}
	if book.Kind != "local" {
		return "", ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+contactColumns+" FROM contacts WHERE book_id=? ORDER BY id", id)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var out strings.Builder
	for rows.Next() {
		r, err := scanContact(rows)
		if err != nil {
			return "", err
		}
		raw := r.raw
		if raw == "" {
			raw, err = encodeEditedCard(r.Contact, "", "3.0")
			if err != nil {
				return "", err
			}
		}
		out.WriteString(strings.TrimRight(raw, "\r\n"))
		out.WriteString("\r\n")
	}
	return out.String(), rows.Err()
}

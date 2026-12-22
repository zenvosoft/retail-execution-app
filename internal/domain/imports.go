package domain

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"

	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

// maxProblems limits the list of mistakes shown for one file.
const maxProblems = 12

// StoreLine is one store as it arrives in a file or over the API. Latitude and
// longitude are text, because an empty value means "not known".
type StoreLine struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Format  string `json:"format"`
	Lat     string `json:"latitude"`
	Lon     string `json:"longitude"`
}

// ParseStores reads a CSV file with the columns code, name and format, and
// optionally address, latitude and longitude, in any order.
func ParseStores(raw []byte) ([]StoreLine, error) {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimPrefix(string(raw), "\ufeff"))
	if strings.TrimSpace(text) == "" {
		return nil, fault.Invalid("file", "The file is empty.")
	}
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.TrimLeadingSpace = -1, true
	switch {
	case strings.Contains(first, ";"):
		r.Comma = ';'
	case strings.Contains(first, "\t"):
		r.Comma = '\t'
	}
	rows, err := r.ReadAll()
	if err != nil && err != io.EOF {
		return nil, fault.Invalid("file", "The file is not a CSV file: %v", err)
	}
	at := make(map[string]int)
	for i, name := range rows[0] {
		at[strings.ToLower(strings.TrimSpace(name))] = i
	}
	for _, need := range []string{"code", "name", "format"} {
		if _, found := at[need]; !found {
			return nil, fault.Invalid("file", "The first line must name the columns code, name and format. \"%s\" is missing.", need)
		}
	}
	var out []StoreLine
	for _, row := range rows[1:] {
		get := func(name string) string {
			if i, found := at[name]; found && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		out = append(out, StoreLine{Code: get("code"), Name: get("name"), Address: get("address"), Format: get("format"), Lat: get("latitude"), Lon: get("longitude")})
	}
	if len(out) == 0 {
		return nil, fault.Invalid("file", "The file has no lines below the column names.")
	}
	return out, nil
}

// ImportStores adds new stores and updates known ones by their code. An empty
// address or position keeps the old value. One wrong line stops everything.
func (s *Service) ImportStores(actor string, lines []StoreLine) (added, changed int, err error) {
	if len(lines) == 0 || len(lines) > 20_000 {
		return 0, 0, fault.Invalid("file", "Send 1 to 20000 stores at a time.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		formats := make(map[string]int64)
		for _, f := range s.formats.List(tx, nil) {
			formats[code(f.Name)] = f.ID
		}
		known := make(map[string]Store)
		for _, x := range s.stores.List(tx, nil) {
			known[x.Code] = x
		}
		seen := make(map[string]bool)
		var problems []string
		for n, l := range lines {
			wrong := func(format string, args ...any) {
				problems = append(problems, fmt.Sprintf("Store %d: ", n+1)+fmt.Sprintf(format, args...))
			}
			key := code(l.Code)
			x := known[key]
			switch {
			case key == "" || len(key) > 30:
				wrong("the code must have 1 to 30 characters.")
				continue
			case seen[key]:
				wrong("the code %s is in the file twice.", key)
				continue
			case l.Name == "" || len(l.Name) > 200 || len(l.Address) > 400:
				wrong("the name is missing, or a text is too long.")
				continue
			case formats[code(l.Format)] == 0:
				wrong("there is no format \"%s\".", l.Format)
				continue
			}
			seen[key] = true
			if x.ID == 0 {
				x.Active = true
			}
			x.Code, x.Name, x.FormatID = key, l.Name, formats[code(l.Format)]
			if l.Address != "" {
				x.Address = l.Address
			}
			if l.Lat != "" || l.Lon != "" {
				lat, e1 := strconv.ParseFloat(strings.ReplaceAll(l.Lat, ",", "."), 64)
				lon, e2 := strconv.ParseFloat(strings.ReplaceAll(l.Lon, ",", "."), 64)
				if e1 != nil || e2 != nil || !(lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180) {
					wrong("\"%s, %s\" is not a position.", l.Lat, l.Lon)
					continue
				}
				x.Located, x.Lat, x.Lon = true, lat, lon
			}
			if x.ID == 0 {
				added++
			} else {
				changed++
			}
			if len(problems) == 0 {
				if err := s.putStore(tx, actor, x.ID, &x); err != nil {
					return err
				}
			}
		}
		if len(problems) > 0 {
			rest := ""
			if len(problems) > maxProblems {
				rest = fmt.Sprintf(" And %d more.", len(problems)-maxProblems)
				problems = problems[:maxProblems]
			}
			return fault.Invalid("file", "Nothing was saved. %s%s", strings.Join(problems, " "), rest)
		}
		return nil
	})
	return added, changed, err
}

// Package item reads and writes Joplin's item text format: an optional title
// line, an optional body (notes only) and a block of "key: value" lines.
//
// Items keep all their properties in the order they were read, including
// properties this program does not use, so that an item written back is
// unchanged apart from the edits made to it.
package item

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Type is a Joplin item type (the type_ property).
type Type int

const (
	TypeNote               Type = 1
	TypeFolder             Type = 2
	TypeSetting            Type = 3
	TypeResource           Type = 4
	TypeTag                Type = 5
	TypeNoteTag            Type = 6
	TypeSearch             Type = 7
	TypeAlarm              Type = 8
	TypeMasterKey          Type = 9
	TypeItemChange         Type = 10
	TypeNoteResource       Type = 11
	TypeResourceLocalState Type = 12
	TypeRevision           Type = 13
	TypeMigration          Type = 14
	TypeSmartFilter        Type = 15
	TypeCommand            Type = 16
)

// Prop is one serialized property. Value is kept in serialized form: times
// as ISO strings and newlines escaped.
type Prop struct {
	Key   string
	Value string
}

// Item is a parsed Joplin item.
type Item struct {
	// HasTitle is false for items written without a title line, such as
	// encrypted items.
	HasTitle bool
	Title    string
	Body     string
	Props    []Prop
}

// ErrMalformed is returned for content that is not a valid item.
var ErrMalformed = errors.New("item: malformed item")

var (
	idPattern  = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
	badExtPath = regexp.MustCompile(`[/\\]|\.\.`)
)

// Parse reads an item the way Joplin's BaseItem.unserialize does.
func Parse(content string) (*Item, error) {
	lines := strings.Split(content, "\n")
	it := &Item{}
	var bodyLines []string
	var props []Prop
	blank := -1
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			blank = i
			break
		}
		p := strings.IndexByte(line, ':')
		if p < 0 {
			return nil, fmt.Errorf("%w: invalid property line %q", ErrMalformed, line)
		}
		props = append(props, Prop{
			Key:   strings.TrimSpace(line[:p]),
			Value: strings.TrimSpace(line[p+1:]),
		})
	}
	for i, j := 0, len(props)-1; i < j; i, j = i+1, j-1 {
		props[i], props[j] = props[j], props[i]
	}
	it.Props = props
	if blank >= 0 {
		bodyLines = lines[:blank]
	}

	if it.Get("type_") == "" {
		return nil, fmt.Errorf("%w: missing type_", ErrMalformed)
	}
	if len(bodyLines) > 0 {
		it.HasTitle = true
		it.Title = bodyLines[0]
		if len(bodyLines) > 2 {
			bodyLines = bodyLines[2:]
		} else {
			bodyLines = nil
		}
	}
	if it.Type() == TypeNote {
		it.Body = strings.Join(bodyLines, "\n")
	}

	if id := it.Get("id"); id != "" && !idPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: invalid id %q", ErrMalformed, id)
	}
	if ext := it.Get("file_extension"); badExtPath.MatchString(ext) {
		return nil, fmt.Errorf("%w: invalid file extension %q", ErrMalformed, ext)
	}
	return it, nil
}

// Serialize writes the item the way Joplin's BaseItem.serialize does.
func (it *Item) Serialize() string {
	var parts []string
	if it.HasTitle {
		parts = append(parts, it.Title)
	}
	if it.Body != "" {
		parts = append(parts, it.Body)
	}
	if len(it.Props) > 0 {
		lines := make([]string, len(it.Props))
		for i, p := range it.Props {
			lines[i] = p.Key + ": " + p.Value
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// Clone returns a deep copy.
func (it *Item) Clone() *Item {
	c := *it
	c.Props = append([]Prop(nil), it.Props...)
	return &c
}

// Has reports whether the property exists.
func (it *Item) Has(key string) bool {
	for _, p := range it.Props {
		if p.Key == key {
			return true
		}
	}
	return false
}

// Get returns the raw serialized value of a property, or "".
func (it *Item) Get(key string) string {
	for _, p := range it.Props {
		if p.Key == key {
			return p.Value
		}
	}
	return ""
}

// Set sets the raw serialized value of a property, appending it before
// type_ if it does not exist yet.
func (it *Item) Set(key, value string) {
	for i, p := range it.Props {
		if p.Key == key {
			it.Props[i].Value = value
			return
		}
	}
	for i, p := range it.Props {
		if p.Key == "type_" {
			it.Props = append(it.Props[:i], append([]Prop{{key, value}}, it.Props[i:]...)...)
			return
		}
	}
	it.Props = append(it.Props, Prop{key, value})
}

// Delete removes a property.
func (it *Item) Delete(key string) {
	for i, p := range it.Props {
		if p.Key == key {
			it.Props = append(it.Props[:i], it.Props[i+1:]...)
			return
		}
	}
}

// ID returns the id property.
func (it *Item) ID() string { return it.Get("id") }

// Type returns the type_ property.
func (it *Item) Type() Type {
	n, _ := strconv.Atoi(it.Get("type_"))
	return Type(n)
}

// ParentID returns the parent_id property.
func (it *Item) ParentID() string { return it.Get("parent_id") }

// Encrypted reports whether the item is an encrypted envelope.
func (it *Item) Encrypted() bool { return it.Get("encryption_applied") == "1" }

// GetText returns a property with Joplin's escaping undone.
func (it *Item) GetText(key string) string { return Unescape(it.Get(key)) }

// SetText sets a property, escaping newlines as Joplin does.
func (it *Item) SetText(key, value string) { it.Set(key, Escape(value)) }

// GetInt returns an integer property, or 0.
func (it *Item) GetInt(key string) int64 {
	n, _ := strconv.ParseInt(it.Get(key), 10, 64)
	return n
}

// SetInt sets an integer property.
func (it *Item) SetInt(key string, v int64) { it.Set(key, strconv.FormatInt(v, 10)) }

// GetTime returns a time property (created_time and the like) in
// milliseconds since the epoch, or 0.
func (it *Item) GetTime(key string) int64 { return ParseTime(it.Get(key)) }

// SetTime sets a time property from milliseconds since the epoch.
func (it *Item) SetTime(key string, ms int64) { it.Set(key, FormatTime(ms)) }

const timeLayout = "2006-01-02T15:04:05.000Z"

// FormatTime formats milliseconds since the epoch as Joplin does. Zero is
// written as an empty value.
func FormatTime(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(timeLayout)
}

// ParseTime parses a Joplin time value into milliseconds since the epoch.
func ParseTime(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// Escape escapes a property value as Joplin's serialize_format does.
func Escape(s string) string {
	s = strings.ReplaceAll(s, `\n`, `\\n`)
	s = strings.ReplaceAll(s, `\r`, `\\r`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\r`)
	return s
}

// Unescape reverses Escape, following Joplin's unserialize_format.
func Unescape(s string) string {
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\r`, "\r")
	s = strings.ReplaceAll(s, "\\\n", `\n`)
	s = strings.ReplaceAll(s, "\\\r", `\r`)
	return s
}

// SystemPath returns the remote file name of an item.
func SystemPath(id string) string { return id + ".md" }

// IsSystemPath reports whether a remote file name is an item file.
func IsSystemPath(name string) bool {
	base := name[strings.LastIndexByte(name, '/')+1:]
	parts := strings.Split(base, ".")
	return len(parts) == 2 && len(parts[0]) == 32 && parts[1] == "md"
}

// PathToID returns the item id of a remote file name.
func PathToID(name string) string {
	base := name[strings.LastIndexByte(name, '/')+1:]
	stem, _, _ := strings.Cut(base, ".")
	parts := strings.Split(stem, "-")
	return parts[len(parts)-1]
}

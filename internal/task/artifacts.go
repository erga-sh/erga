package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Artifacts is the list of external references in artifacts.json.
type Artifacts struct {
	Version   int64      `json:"version"`
	Artifacts []Artifact `json:"artifacts"`
}

// Artifact describes externally stored content. Size is measured in bytes.
type Artifact struct {
	Name      string `json:"name"`
	URI       string `json:"uri"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}

var (
	uriPattern    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:([A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=-]|%[0-9A-Fa-f]{2})*$`)
	digestPattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

// ParseArtifacts reads and validates artifacts.json contents.
func ParseArtifacts(data []byte) (Artifacts, error) {
	var doc Artifacts
	var entries []json.RawMessage
	if err := decodeObject(data, "", []jsonField{
		{"version", (*jsonInteger)(&doc.Version)},
		{"artifacts", &entries},
	}); err != nil {
		return Artifacts{}, err
	}
	doc.Artifacts = make([]Artifact, len(entries))
	for i, entry := range entries {
		ref := &doc.Artifacts[i]
		if err := decodeObject(entry, fmt.Sprintf("artifacts[%d]", i), []jsonField{
			{"name", &ref.Name},
			{"uri", &ref.URI},
			{"media_type", &ref.MediaType},
			{"size", (*jsonInteger)(&ref.Size)},
			{"sha256", &ref.SHA256},
		}); err != nil {
			return Artifacts{}, err
		}
	}
	if err := doc.Validate(); err != nil {
		return Artifacts{}, err
	}
	return doc, nil
}

// Validate checks the artifacts.json version and each external reference.
func (a Artifacts) Validate() error {
	if a.Version != Version {
		return fmt.Errorf("version: must be %d", Version)
	}
	if a.Artifacts == nil {
		return fmt.Errorf("artifacts: must be an array")
	}
	for i, ref := range a.Artifacts {
		if ref.Name == "" || !utf8.ValidString(ref.Name) {
			return fmt.Errorf("artifacts[%d].name: must be non-empty UTF-8", i)
		}
		if err := validateURI(ref.URI); err != nil {
			return fmt.Errorf("artifacts[%d].uri: %w", i, err)
		}
		if ref.MediaType == "" || !utf8.ValidString(ref.MediaType) {
			return fmt.Errorf("artifacts[%d].media_type: must be non-empty UTF-8", i)
		}
		if ref.Size < 0 {
			return fmt.Errorf("artifacts[%d].size: must be a non-negative integer", i)
		}
		if !digestPattern.MatchString(ref.SHA256) {
			return fmt.Errorf("artifacts[%d].sha256: must contain 64 hexadecimal digits", i)
		}
	}
	return nil
}

// Marshal validates and returns stable, indented artifacts.json contents.
func (a Artifacts) Marshal() ([]byte, error) {
	if err := a.Validate(); err != nil {
		return nil, err
	}
	return marshalDocument(a)
}

func validateURI(value string) error {
	if !uriPattern.MatchString(value) {
		return errors.New("must be an absolute URI")
	}
	u, err := url.Parse(value)
	if err != nil || !u.IsAbs() {
		return errors.New("must be an absolute URI")
	}
	if u.User != nil {
		return errors.New("must not contain userinfo (username or password)")
	}
	host := u.Hostname()
	if strings.Contains(host, ":") && (!strings.HasPrefix(u.Host, "[") || net.ParseIP(host) == nil) {
		return errors.New("must be an absolute URI")
	}
	return nil
}

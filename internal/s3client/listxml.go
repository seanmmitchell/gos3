package s3client

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
)

// Leave room for URL-encoded keys, version IDs and metadata on a full page.
const maxListResponse = 16 << 20

// listTokens counts direct children before encoding/xml appends to a slice.
// Feed raw tokens to NewTokenDecoder so it resolves namespaces only once.
type listTokens struct {
	src              *xml.Decoder
	depth, remaining int
}

func (s *listTokens) Token() (xml.Token, error) {
	tok, err := s.src.RawToken()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case xml.StartElement:
		if s.depth == 1 {
			switch v.Name.Local {
			case "Contents", "CommonPrefixes", "Version", "DeleteMarker", "Upload", "Part":
				s.remaining--
				if s.remaining < 0 {
					return nil, fmt.Errorf("remote exceeded requested page size")
				}
			}
		}
		s.depth++
	case xml.EndElement:
		s.depth--
	}
	return tok, nil
}

// decodeList reads the root once to distinguish a successful page from
// an S3 error carried in a 200 response.
func decodeList(op string, resp *http.Response, out any, max int) error {
	defer resp.Body.Close()
	if max <= 0 {
		max = 1000
	}
	body := &io.LimitedReader{R: resp.Body, N: maxListResponse + 1}
	tooLarge := func() error {
		return &Error{Op: op, Err: fmt.Errorf("list response too large (limit %d bytes)", maxListResponse)}
	}
	if resp.ContentLength > maxListResponse {
		return tooLarge()
	}
	d := xml.NewTokenDecoder(&listTokens{src: xml.NewDecoder(body), remaining: max})
	var start xml.StartElement
	for {
		tok, err := d.Token()
		if body.N == 0 {
			return tooLarge()
		}
		if err != nil {
			return &Error{Op: op, Err: err}
		}
		if root, ok := tok.(xml.StartElement); ok {
			start = root
			break
		}
	}
	var failure struct {
		Code, Message string
		RequestID     string `xml:"RequestId"`
	}
	if start.Name.Local == "Error" {
		out = &failure
	}
	err := d.DecodeElement(out, &start)
	// Include any trailing bytes (and detect an overrun on a chunked body).
	if err == nil {
		_, err = io.Copy(io.Discard, body)
	}
	if body.N == 0 {
		return tooLarge()
	}
	if err != nil {
		return &Error{Op: op, Err: err}
	}
	if start.Name.Local == "Error" {
		return &Error{Op: op, StatusCode: http.StatusInternalServerError, Code: failure.Code, Message: failure.Message, RequestID: failure.RequestID, Header: resp.Header.Clone()}
	}
	return nil
}

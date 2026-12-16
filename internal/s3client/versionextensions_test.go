package s3client

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestVersionListSkipsExtensions(t *testing.T) {
	doc := "<ListVersionsResult><Extra/><Version><Key>a</Key></Version><Extra><Version/></Extra><DeleteMarker><Key>b</Key></DeleteMarker></ListVersionsResult>"
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(doc)), ContentLength: int64(len(doc))}
	var page listVersionsResult
	if err := decodeList("ListObjectVersions", resp, &page, 2); err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 2 || page.Entries[0].Key != "a" || page.Entries[1].Key != "b" {
		t.Fatalf("entries: %+v", page.Entries)
	}
}

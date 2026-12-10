package harness

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestSignAWSMatchesThePublishedExample checks the signer against AWS's own
// documented example (the S3 GET of "test.txt" with a Range header). The
// signature there is fixed by the documentation, so it catches any change to
// the canonical request, the key chain or the header order.
func TestSignAWSMatchesThePublishedExample(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-9")
	cred := awsCredential{AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

	signAWS(req, nil, "us-east-1", "s3", cred, now, "range")

	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization =\n  %s\nwant\n  %s", got, want)
	}
}

func TestSignAWSAddsTheSessionTokenWhenThereIsOne(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-west-2.amazonaws.com/model/x/converse", strings.NewReader("{}"))
	cred := awsCredential{AccessKeyID: "AKID", SecretAccessKey: "SECRET", SessionToken: "TOKEN"}
	signAWS(req, []byte("{}"), "us-west-2", "bedrock", cred, time.Now())

	if got := req.Header.Get("x-amz-security-token"); got != "TOKEN" {
		t.Errorf("x-amz-security-token = %q, want TOKEN", got)
	}
	if auth := req.Header.Get("Authorization"); !strings.Contains(auth, "x-amz-security-token") {
		t.Errorf("Authorization does not sign the session token: %s", auth)
	}
}

func TestCanonicalQueryIsSortedAndEncoded(t *testing.T) {
	if got, want := canonicalQuery("b=2&a=1&a=0"), "a=0&a=1&b=2"; got != want {
		t.Errorf("canonicalQuery = %q, want %q", got, want)
	}
	if got, want := canonicalQuery("q=a b"), "q=a%20b"; got != want {
		t.Errorf("canonicalQuery = %q, want %q", got, want)
	}
}

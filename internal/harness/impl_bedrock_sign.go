package harness

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// This file signs requests for Amazon Web Services (AWS Signature Version 4).
// Bedrock needs it: every request must carry proof that it was made with the
// account's AWS credential. It is plain cryptography from the standard library,
// so nothing here needs a C library or an AWS program to be installed.

const awsSignAlgorithm = "AWS4-HMAC-SHA256"

// awsCredential is one AWS identity: the access key id, its secret, and the
// optional session token of a temporary credential.
type awsCredential struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// signAWS adds the AWS signature headers to req, signing the given body.
// extraHeaders names any further headers already set on req that must be
// signed too (Bedrock needs none).
func signAWS(req *http.Request, body []byte, region, service string, cred awsCredential, now time.Time, extraHeaders ...string) {
	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := hexSHA256(body)

	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	if cred.SessionToken != "" {
		req.Header.Set("x-amz-security-token", cred.SessionToken)
	}

	signed := append([]string{"host", "x-amz-content-sha256", "x-amz-date"}, extraHeaders...)
	if cred.SessionToken != "" {
		signed = append(signed, "x-amz-security-token")
	}
	sort.Strings(signed)

	var canonicalHeaders strings.Builder
	for _, name := range signed {
		value := req.Header.Get(name)
		if name == "host" {
			value = req.URL.Host
		}
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(value) + "\n")
	}
	signedHeaders := strings.Join(signed, ";")

	uri := req.URL.EscapedPath()
	if uri == "" {
		uri = "/"
	}
	canonicalRequest := strings.Join([]string{
		req.Method, uri, canonicalQuery(req.URL.RawQuery),
		canonicalHeaders.String(), signedHeaders, payloadHash,
	}, "\n")

	scope := strings.Join([]string{dateStamp, region, service, "aws4_request"}, "/")
	stringToSign := strings.Join([]string{
		awsSignAlgorithm, amzDate, scope, hexSHA256([]byte(canonicalRequest)),
	}, "\n")

	key := hmacSHA256([]byte("AWS4"+cred.SecretAccessKey), dateStamp)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, stringToSign))

	req.Header.Set("Authorization", awsSignAlgorithm+" Credential="+cred.AccessKeyID+"/"+scope+
		", SignedHeaders="+signedHeaders+", Signature="+signature)
}

// canonicalQuery sorts and encodes the query, as the signature requires.
func canonicalQuery(raw string) string {
	if raw == "" {
		return ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := values[k]
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, awsEscape(k)+"="+awsEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

// awsEscape percent-encodes one query part the way AWS expects: everything
// but the unreserved characters.
func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func hexSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// Package aws signs requests for Amazon Web Services (AWS Signature Version
// 4). It is plain cryptography from the standard library, so nothing here needs
// a C library or an AWS program to be installed.
//
// This file is the package's whole public surface. Start with Sign.
package aws

import (
	"net/http"
	"time"
)

// Credential is one AWS identity: the access key id, its secret, and the
// optional session token of a temporary credential.
type Credential struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// Sign adds the AWS signature headers to req, signing the given body.
// region and service name the AWS API (for example "us-east-1" and
// "bedrock"). extraHeaders names any further headers already set on req that
// must be signed too.
func Sign(req *http.Request, body []byte, region, service string, cred Credential, now time.Time, extraHeaders ...string) {
	sign(req, body, region, service, cred, now, extraHeaders...)
}

//go:build darwin

package x509

import (
	"crypto/x509/internal/macos"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
)

// legacySecTrustForce makes systemVerify use the older-macOS SecTrust calls
// regardless of version. Tests only.
var legacySecTrustForce bool

var legacySecTrustByVersion = sync.OnceValue(func() bool {
	major, minor, ok := legacySecTrustMacOSVersion()
	return ok && (major < 10 || (major == 10 && minor < 15))
})

// legacySecTrust reports whether systemVerify must use SecTrustEvaluate (10.3)
// and SecTrustGetCertificateAtIndex (10.7) instead of SecTrustEvaluateWithError (10.14) and
// SecTrustCopyCertificateChain (10.15), which older macOS lacks. 10.15+ keeps upstream's calls.
func legacySecTrust() bool {
	return legacySecTrustForce || legacySecTrustByVersion()
}

// CSSM result codes (cssmerr.h, Apple TP) that SecTrustGetCssmResultCode reports for the
// failures Go types; observed on OS X 10.9.5.
const (
	legacySecTrustCssmErrTPCertExpired           = -2147409654 // CSSMERR_TP_CERT_EXPIRED
	legacySecTrustCssmErrTPNotTrusted            = -2147409622 // CSSMERR_TP_NOT_TRUSTED
	legacySecTrustCssmErrAppleTPHostnameMismatch = -2147408896 // CSSMERR_APPLETP_HOSTNAME_MISMATCH
)

// legacySecTrustEvaluate runs Apple's evaluation through SecTrustEvaluate and maps a
// failure to the error upstream's SecTrustEvaluateWithError path would return.
func legacySecTrustEvaluate(c *Certificate, opts *VerifyOptions, trustObj macos.CFRef) error {
	result, err := macos.SecTrustEvaluate(trustObj)
	if err != nil {
		return err
	}
	switch macos.SecTrustResultType(result) {
	case macos.SecTrustResultProceed, macos.SecTrustResultUnspecified:
		return nil
	case macos.SecTrustResultDeny:
		return UnknownAuthorityError{Cert: c}
	}
	code, err := macos.SecTrustGetCssmResultCode(trustObj)
	if err != nil {
		return err
	}
	switch code {
	case legacySecTrustCssmErrTPCertExpired:
		return CertificateInvalidError{c, Expired, "certificate has expired"}
	case legacySecTrustCssmErrAppleTPHostnameMismatch:
		return HostnameError{c, opts.DNSName}
	case legacySecTrustCssmErrTPNotTrusted:
		return UnknownAuthorityError{Cert: c}
	}
	return fmt.Errorf("x509: SecTrustEvaluate result %d, CSSM result %d", int32(result), code)
}

// legacySecTrustMacOSVersion reads ProductVersion from SystemVersion.plist, present on every
// macOS, without spawning sw_vers (this runs inside any program that verifies a certificate).
func legacySecTrustMacOSVersion() (major, minor int, ok bool) {
	data, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return 0, 0, false
	}
	s := string(data)
	i := strings.Index(s, "<key>ProductVersion</key>")
	if i < 0 {
		return 0, 0, false
	}
	rest := s[i:]
	a := strings.Index(rest, "<string>")
	b := strings.Index(rest, "</string>")
	if a < 0 || b < 0 || b < a {
		return 0, 0, false
	}
	parts := strings.SplitN(rest[a+len("<string>"):b], ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	return major, minor, err1 == nil && err2 == nil
}

// Package downloader has what the clients for SABnzbd, NZBGet, and qBittorrent share.
package downloader

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxTextRunes = 500
	// maxTitleBytes leaves room for the mark. Programs and disks cut a name at about 250
	// characters, at its end, and the mark would be lost.
	maxTitleBytes = 150
)

// Failure is an error without a cause outside of the answer.
func Failure(kind core.DownloadClientKind, operation string, reason core.DownloadClientReason) *core.DownloadClientError {
	return &core.DownloadClientError{Kind: kind, Operation: operation, Reason: reason}
}

// CallFailure reads an error of the guard. Its Delivery says whether the client can have
// acted on the call.
func CallFailure(kind core.DownloadClientKind, operation string, err error) *core.DownloadClientError {
	failed := Failure(kind, operation, core.DownloadClientUnreachable)
	failed.Delivery, failed.Err = core.DownloadNotSent, err
	refused, ok := errors.AsType[*outbound.Error](err)
	if !ok {
		return failed
	}
	failed.Detail = string(refused.Reason)
	if refused.Arrived {
		failed.Delivery = core.DownloadUncertain
	}
	switch refused.Reason {
	case outbound.FailedTimeout:
		failed.Reason = core.DownloadClientTimeout
	case outbound.FailedCanceled, outbound.FailedCertificate, outbound.FailedUnreachable, outbound.RefusedStopped:
	case outbound.FailedTooLarge, outbound.RefusedRedirects:
		failed.Reason = core.DownloadClientMalformed
	default: // Every other reason is a refused address or body.
		failed.Reason = core.DownloadClientBlocked
	}
	return failed
}

// WithDelivery returns the error with what it says about an addition. Other calls say
// nothing. It is a copy, because somebody else can have the first one.
func WithDelivery(err error, delivery core.DownloadDelivery) error {
	failed, ok := errors.AsType[*core.DownloadClientError](err)
	if !ok {
		return err
	}
	changed := *failed
	changed.Delivery = delivery
	return &changed
}

// ReasonOf returns the reason of an error of a download client, or nothing.
func ReasonOf(err error) core.DownloadClientReason {
	if failed, ok := errors.AsType[*core.DownloadClientError](err); ok {
		return failed.Reason
	}
	return ""
}

// NZBGet has two numbers, and had three for some versions.
var versionNumber = regexp.MustCompile(`^v?(\d{1,4})\.(\d{1,4})(?:\.(\d{1,4}))?(.{0,20})$`)

// ReadVersion returns the numbers of a version, and whether it is the oldest one or
// a later one. A test version of the oldest one comes before it.
func ReadVersion(text string, oldest [3]int) (version string, supported bool) {
	parts := versionNumber.FindStringSubmatch(strings.TrimSpace(text))
	if parts == nil {
		return "", false
	}
	var numbers [3]int
	for index := range numbers {
		if parts[index+1] == "" {
			break // No third one.
		}
		number, err := strconv.Atoi(parts[index+1])
		if err != nil {
			return "", false
		}
		numbers[index] = number
	}
	order := slices.Compare(numbers[:], oldest[:])
	return strings.TrimRight(strings.Join(parts[1:4], "."), "."), order > 0 || order == 0 && parts[4] == ""
}

// Shown returns a text of a client for a page: short, and never with a credential.
func Shown(value string, holdsSecret func(string) bool) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	if holdsSecret(value) {
		return ""
	}
	if utf8.RuneCountInString(value) > maxTextRunes {
		value = string([]rune(value)[:maxTextRunes])
	}
	return value
}

// CleanName replaces what a file or a folder cannot have in its name on one of the systems.
// The last two are line breaks for JSON.
var CleanName = strings.NewReplacer(
	"/", "-", `\`, "-", ":", "-", "*", "-", "?", "-", `"`, "'", "<", "-", ">", "-", "|", "-", "\u2028", " ", "\u2029", " ",
)

// MarkedName puts the mark after the title of a release. clean replaces what this client
// or its disk does not take in a name.
func MarkedName(title string, mark core.DownloadMark, clean *strings.Replacer) string {
	title = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) || character == unicode.ReplacementChar {
			return -1
		}
		return character
	}, title)
	title = clean.Replace(title) // Last, because a line break can stand inside of what it looks for.
	if len(title) > maxTitleBytes {
		title = strings.ToValidUTF8(title[:maxTitleBytes], "")
	}
	return strings.TrimSpace(strings.TrimSpace(title) + " [" + string(mark) + "]")
}

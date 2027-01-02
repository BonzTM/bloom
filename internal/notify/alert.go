package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// alertReasons says in words why something fails. A code that is not here adds nothing.
var alertReasons = map[string]string{
	string(core.ConnectionUnreachable):        "It cannot be reached.",
	string(core.ConnectionUnauthorized):       "It refuses the stored key.",
	string(core.ConnectionNotFound):           "Something else answers at its address.",
	string(core.ConnectionMalformed):          "Its answers do not make sense.",
	string(core.IndexerUnavailable):           "It cannot be reached.",
	string(core.IndexerTimeout):               "It does not answer in time.",
	string(core.IndexerLimited):               "It says that it got too many calls.",
	string(core.IndexerLimitOrKey):            "It got too many calls, or it refuses the stored key. It does not say which.",
	string(core.IndexerUnknownAnswer):         "It answers in a way that Bloom does not know.",
	string(core.IndexerRejected):              "It refuses the search.",
	string(core.IndexerMissingCredentials):    "Bloom has no key for it any more.",
	string(core.IndexerNeedsCookie):           "It needs a new cookie of your browser.",
	string(core.IndexerLoginRefused):          "It refuses the name and the password.",
	string(core.IndexerNoLoginForm):           "Its page does not have the login form that Bloom expects.",
	string(core.IndexerNeedsCode):             "It needs a new code of your app.",
	string(core.IndexerLoginPaused):           "Bloom has sent the password as often as it does in a day.",
	string(core.IndexerLoginUnclear):          "Bloom cannot tell whether it took the password.",
	string(core.IndexerNeedsHelper):           "A bot check stands before it, which Bloom cannot pass without a helper.",
	"bot_check_elsewhere":                     "A bot check stands before another host that it uses.",
	string(core.IndexerUnreadable):            "This version of Bloom cannot use its definition.",
	string(core.IndexerNeedsPicture):          "It shows a picture that a person has to read.",
	string(core.IndexerPictureUnusable):       "Its login has no picture that Bloom can show.",
	string(core.IndexerLoginOrPictureRefused): "It refuses the login or the answer to its picture.",
	string(core.IndexerHelperAway):            "The helper for its bot check does not answer.",
	string(core.IndexerHelperFailed):          "The helper could not pass its bot check.",
	string(core.IndexerCheckStays):            "Its bot check stands there again right after the helper has passed it.",
}

// alertWords are the words for one kind of alert.
type alertWords struct {
	// fails and works begin the subjects.
	fails, works string
	// unnamed stands for a name that a message must not have.
	unnamed string
}

var alertTexts = map[core.AlertKind]alertWords{
	core.AlertServiceFails: {"Service fails", "Service works again", "A connected service"},
	core.AlertIndexerFails: {"Indexer fails", "Indexer works again", "An indexer"},
}

// backupReasons says in words why there is no good backup.
var backupReasons = map[string]string{
	string(core.BackupDirectoryMissing):     "The directory does not exist. Check the mount.",
	string(core.BackupDirectoryNotWritable): "Bloom may not write into the directory.",
	string(core.BackupDirectoryFull):        "The directory is full.",
	string(core.BackupLastFileMissing):      "The newest backup is not in the directory. Check the mount, or confirm the directory under Settings, Backup.",
	string(core.BackupInterrupted):          "Bloom ended before the backup was complete.",
	string(core.BackupTimedOut):             "The backup was not complete in time. The volume may not answer.",
	core.AlertReasonBackupTooOld:            "The last good backup is older than two days.",
}

func backupText(reason string, ended bool, since string) (subject, body string) {
	if ended {
		return "Backup works again", fmt.Sprintf("Bloom makes daily backups again. They failed first at %s.", since)
	}
	body = fmt.Sprintf("Bloom has made no good daily backup since %s.", since)
	return "Backup fails", strings.TrimSpace(body + " " + backupReasons[reason])
}

// sendsReasons says in words why downloads do not get through to a client that works.
var sendsReasons = map[string]string{
	core.AlertReasonSendsRefused:   "It refused the last 3 releases.",
	core.AlertReasonTakesNothing:   "The client works, but a setting there stops every release. The download names it.",
	core.AlertReasonSendsUncertain: "Bloom does not know whether the client took a release, and does not send it again by itself. Send it again, or give it up.",
}

func sendsText(name, reason string, ended bool, since string) (subject, body string) {
	if name == "" {
		name = "a download client"
	}
	if ended {
		return "Downloads are no longer stuck: " + name,
			fmt.Sprintf("No download for %s has been stuck for %d minutes. The first one was stuck at %s.", name, core.AlertQuietAfter/time.Minute, since)
	}
	body = fmt.Sprintf("Downloads for %s have been stuck since %s. %s", name, since, sendsReasons[reason])
	return "Downloads are stuck: " + name, strings.TrimSpace(body)
}

// renderAlert writes its own text. The templates of a channel are for requests and
// playback. An alert never has a link, because it must not show an address.
func renderAlert(payload core.NotificationPayload) core.RenderedNotification {
	since := payload.AlertSince.UTC().Format("2006-01-02 15:04") + " UTC"
	ended := payload.EventType == core.NotificationEventAlertEnded
	var subject, body string
	switch payload.AlertKind {
	case core.AlertNoIndexerAnswers:
		subject, body = noIndexerText(ended, since)
	case core.AlertBackupFails:
		subject, body = backupText(payload.Reason, ended, since)
	case core.AlertSendsStuck:
		subject, body = sendsText(payload.Title, payload.Reason, ended, since)
	default:
		subject, body = failureText(payload, ended, since)
	}
	return core.RenderedNotification{Subject: subject, PlainBody: body, MarkdownBody: body, Payload: payload}
}

func noIndexerText(ended bool, since string) (subject, body string) {
	if ended {
		return "Indexers answer again", fmt.Sprintf("At least one indexer has worked for %d minutes again. None had since %s.",
			core.AlertQuietAfter/time.Minute, since)
	}
	return "No indexer answers", fmt.Sprintf("None of your indexers has given a good answer since %s.", since)
}

// failureText is for one thing that fails. A kind of a later version is a service too.
func failureText(payload core.NotificationPayload, ended bool, since string) (subject, body string) {
	words, known := alertTexts[payload.AlertKind]
	if !known {
		words = alertTexts[core.AlertServiceFails]
	}
	name := payload.Title
	if name == "" {
		name = words.unnamed
	}
	if ended {
		return words.works + ": " + name, fmt.Sprintf("%s has worked for %d minutes again. It failed first at %s.",
			name, core.AlertQuietAfter/time.Minute, since)
	}
	body = fmt.Sprintf("%s has given no good answer since %s. %s", name, since, alertReasons[payload.Reason])
	return words.fails + ": " + name, strings.TrimSpace(body)
}

package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// alertReasons says in words why something fails. A code that is not here adds nothing.
var alertReasons = map[string]string{
	string(core.ConnectionUnreachable):  "It cannot be reached.",
	string(core.ConnectionUnauthorized): "It refuses the stored key.",
	string(core.ConnectionNotFound):     "Something else answers at its address.",
	string(core.ConnectionMalformed):    "Its answers do not make sense.",
	string(core.IndexerUnavailable):     "It cannot be reached.",
	string(core.IndexerTimeout):         "It does not answer in time.",
	string(core.IndexerLimited):         "It says that it got too many calls.",
	string(core.IndexerRejected):        "It refuses the search.",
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

// renderAlert writes its own text. The templates of a channel are for requests and
// playback. An alert never has a link, because it must not show an address.
func renderAlert(payload core.NotificationPayload) core.RenderedNotification {
	since := payload.AlertSince.UTC().Format("2006-01-02 15:04") + " UTC"
	ended := payload.EventType == core.NotificationEventAlertEnded
	var subject, body string
	if payload.AlertKind == core.AlertNoIndexerAnswers {
		subject, body = noIndexerText(ended, since)
	} else {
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

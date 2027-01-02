package notify

import (
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// alertReasons says in words why a service fails. A code that is not here adds nothing.
var alertReasons = map[string]string{
	string(core.ConnectionUnreachable):  "It cannot be reached.",
	string(core.ConnectionUnauthorized): "It refuses the stored key.",
	string(core.ConnectionNotFound):     "Something else answers at its address.",
	string(core.ConnectionMalformed):    "Its answers do not make sense.",
}

// renderAlert writes its own text. The templates of a channel are for requests and
// playback. An alert never has a link, because it must not show an address.
func renderAlert(payload core.NotificationPayload) core.RenderedNotification {
	name := payload.Title
	if name == "" {
		name = "A connected service"
	}
	since := payload.AlertSince.UTC().Format("2006-01-02 15:04") + " UTC"
	subject := "Service fails: " + name
	body := fmt.Sprintf("%s has given no good answer since %s.", name, since)
	if reason := alertReasons[payload.Reason]; reason != "" {
		body += " " + reason
	}
	if payload.EventType == core.NotificationEventAlertEnded {
		subject = "Service works again: " + name
		body = fmt.Sprintf("%s has worked for %d minutes again. It failed first at %s.",
			name, core.AlertQuietAfter/time.Minute, since)
	}
	return core.RenderedNotification{Subject: subject, PlainBody: body, MarkdownBody: body, Payload: payload}
}

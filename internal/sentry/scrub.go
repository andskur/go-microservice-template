package sentry

import (
	"net/url"

	sentrygo "github.com/getsentry/sentry-go"
)

// noDataCollection disables every category of automatic data collection.
func noDataCollection() *sentrygo.DataCollection {
	off := &sentrygo.KeyValueCollectionBehavior{Mode: sentrygo.CollectionOff}

	return &sentrygo.DataCollection{
		UserInfo:    sentrygo.Set(false),
		Cookies:     off,
		HTTPHeaders: &sentrygo.HeaderCollectionConfig{Request: off, Response: off},
		HTTPBodies:  []sentrygo.BodyType{},
		QueryParams: off,
	}
}

// scrubEvent runs first in the BeforeSend and BeforeSendTransaction hooks. It
// is a last line of defense against PII: request bodies, cookies, headers,
// query strings, URL userinfo and breadcrumbs are dropped and the user is
// reduced to an opaque ID.
//
// It cannot know which parts of an error message or panic string are user
// input: those are sent as they are. Event filters (WithEventFilter) are the
// place to redact them.
func scrubEvent(event *sentrygo.Event, _ *sentrygo.EventHint) *sentrygo.Event {
	if event == nil {
		return nil
	}

	if event.Request != nil {
		event.Request.URL = scrubURL(event.Request.URL)
		event.Request.Data = ""
		event.Request.Cookies = ""
		event.Request.QueryString = ""
		event.Request.Headers = nil
		event.Request.Env = nil
	}

	event.User = sentrygo.User{ID: event.User.ID}

	// Breadcrumbs are dropped at the source too (dropBreadcrumb); clearing them
	// here also covers any that reach the event another way.
	event.Breadcrumbs = nil

	return event
}

// dropBreadcrumb is the BeforeBreadcrumb hook: no breadcrumb is ever recorded,
// so a later log hook cannot attach log lines (with their arguments) to events.
func dropBreadcrumb(_ *sentrygo.Breadcrumb, _ *sentrygo.BreadcrumbHint) *sentrygo.Breadcrumb {
	return nil
}

// scrubURL removes userinfo, query string and fragment from a URL. A URL that
// cannot be parsed is dropped entirely.
func scrubURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

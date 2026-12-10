package sentry

import (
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

// scrubEvent is the BeforeSend hook. It is a last line of defense against
// PII: request bodies, cookies, headers and query strings are dropped and the
// user is reduced to an opaque ID.
func scrubEvent(event *sentrygo.Event, _ *sentrygo.EventHint) *sentrygo.Event {
	if event == nil {
		return nil
	}

	if event.Request != nil {
		event.Request.Data = ""
		event.Request.Cookies = ""
		event.Request.QueryString = ""
		event.Request.Headers = nil
		event.Request.Env = nil
	}

	event.User = sentrygo.User{ID: event.User.ID}

	return event
}

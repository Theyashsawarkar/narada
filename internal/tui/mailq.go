package tui

import (
	"context"

	"github.com/Theyashsawarkar/narada/internal/app"
	"github.com/Theyashsawarkar/narada/internal/store"
)

// inverse is the verb that undoes a mail verb.
var inverse = map[string]string{
	"archive": "unarchive", "unarchive": "archive", "trash": "untrash", "untrash": "trash",
	"read": "unread", "unread": "read", "star": "unstar", "unstar": "star",
}

// byAccount groups thread ids by the account each belongs to (fallback:
// the account given), keeping their order.
func byAccount(a *app.App, fallback string, ids []string) (order []string, groups map[string][]string) {
	groups = map[string][]string{}
	for _, id := range ids {
		acc := fallback
		if t, err := a.Store.FindThread(id); err == nil {
			acc = t.Account // the unified inbox mixes accounts
		}
		if _, ok := groups[acc]; !ok {
			order = append(order, acc)
		}
		groups[acc] = append(groups[acc], id)
	}
	return order, groups
}

// mailVerbAll does a mail verb to many threads: one batched change per
// account. What Gmail can't take now waits in the queue, and comes back
// as one *app.QueuedError for all of them.
func mailVerbAll(ctx context.Context, a *app.App, account, verb string, ids []string) error {
	order, groups := byAccount(a, account, ids)
	return eachAccount(order, groups, func(acc string, list []string) error {
		return a.MailVerb(ctx, acc, verb, list)
	})
}

// labelAll adds (on) or removes a label on many threads, batched.
func labelAll(ctx context.Context, a *app.App, ts []store.Thread, label string, on bool) error {
	var ids []string
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	order, groups := byAccount(a, ts[0].Account, ids)
	return eachAccount(order, groups, func(acc string, list []string) error {
		if on {
			return a.ModifyMany(ctx, acc, list, []string{label}, nil)
		}
		return a.ModifyMany(ctx, acc, list, nil, []string{label})
	})
}

func eachAccount(order []string, groups map[string][]string, f func(acc string, list []string) error) error {
	return app.EachAccount(order, groups, f)
}

package subscription

import (
	"errors"
	"strconv"
	"strings"
)

// Record is one stored entry of a group: an Entry with the ID that outlives updates, so the choice of a server stays.
type Record struct {
	ID int64 `json:"id"`
	Entry
}

// contentKey is a record's content without its name: the same server keeps its ID under a new name.
func contentKey(e Entry) string {
	if e.Server != nil {
		s := e.Server
		return "ss|" + s.Method + "|" + s.Password + "|" + s.Host + "|" + strconv.Itoa(int(s.Port)) + "|" + linkQuery(e.Raw)
	}
	// Only links have a name fragment. A '#' inside a document field
	// (password, CONNECT header, unknown option) is part of the content.
	switch e.Scheme {
	case "sing-box", "clash", "document":
		return e.Scheme + "|" + e.Raw
	}
	raw := e.Raw
	if hash := strings.LastIndexByte(raw, '#'); hash >= 0 {
		raw = raw[:hash]
	}
	return e.Scheme + "|" + raw
}

// identityKey is where a server is: the same address with new keys is the same server, updated.
func identityKey(e Entry) string {
	if e.Server != nil {
		return "ss|" + e.Server.Address()
	}
	if e.Type != "" && e.Address != "" {
		return e.Type + "|" + e.Address
	}
	return contentKey(e)
}

func linkQuery(raw string) string {
	if hash := strings.LastIndexByte(raw, '#'); hash >= 0 {
		raw = raw[:hash]
	}
	if q := strings.IndexByte(raw, '?'); q >= 0 {
		return raw[q+1:]
	}
	return ""
}

// ReconcileResult is a group's list after an update. Added, Updated and Removed are names for the update's report.
type ReconcileResult struct {
	Records []Record
	Added   []string
	Updated []string
	Removed []string
	// RemovedIDs are the old records that are gone: a choice among them is lost and must be said, never moved silently.
	RemovedIDs []int64
}

// Reconcile pairs a group's old records with the entries of a new answer (Subscription::Reconcile): first by content,
// then by address among what content left, then by name. A paired entry keeps the old ID; a new one gets newID().
// Entries Crown cannot run take part as they are, by their raw text, so a mixed list keeps them.
func Reconcile(old []Record, incoming []Entry, newID func() int64) ReconcileResult {
	var result ReconcileResult
	byContent := map[string][]int{}
	for i, r := range old {
		k := contentKey(r.Entry)
		byContent[k] = append(byContent[k], i)
	}
	arrived := map[string]bool{}
	for _, e := range incoming {
		arrived[contentKey(e)] = true
	}

	pairedOld := make([]bool, len(old))
	pairOf := make([]int, len(incoming))
	reused := make([]bool, len(incoming))
	for i, e := range incoming {
		pairOf[i] = -1
		k := contentKey(e)
		if list := byContent[k]; len(list) > 0 {
			pairOf[i], byContent[k] = list[0], list[1:]
			pairedOld[pairOf[i]] = true
			reused[i] = true
		}
	}

	// Address pairing only sees what the content pass never saw.
	byIdentity := map[string][]int{}
	for i, r := range old {
		if pairedOld[i] || arrived[contentKey(r.Entry)] {
			continue
		}
		k := identityKey(r.Entry)
		byIdentity[k] = append(byIdentity[k], i)
	}
	known := map[string]bool{}
	for _, r := range old {
		known[contentKey(r.Entry)] = true
	}
	for i, e := range incoming {
		if pairOf[i] >= 0 || known[contentKey(e)] {
			continue
		}
		k := identityKey(e)
		if list := byIdentity[k]; len(list) > 0 {
			pairOf[i], byIdentity[k] = list[0], list[1:]
			pairedOld[pairOf[i]] = true
		}
	}

	// Best effort on what both passes left, duplicates included: by name.
	byName := map[string][]int{}
	for i, r := range old {
		if pairedOld[i] || r.Name == "" {
			continue
		}
		byName[r.Name] = append(byName[r.Name], i)
	}
	for i, e := range incoming {
		if pairOf[i] >= 0 || e.Name == "" {
			continue
		}
		if list := byName[e.Name]; len(list) > 0 {
			pairOf[i], byName[e.Name] = list[0], list[1:]
			pairedOld[pairOf[i]] = true
		}
	}

	for i, r := range old {
		if !pairedOld[i] {
			result.Removed = append(result.Removed, displayName(r.Entry))
			result.RemovedIDs = append(result.RemovedIDs, r.ID)
		}
	}
	for i, e := range incoming {
		if pairOf[i] < 0 {
			result.Records = append(result.Records, Record{ID: newID(), Entry: e})
			result.Added = append(result.Added, displayName(e))
			continue
		}
		previous := old[pairOf[i]]
		result.Records = append(result.Records, Record{ID: previous.ID, Entry: e})
		if !reused[i] || previous.Name != e.Name {
			result.Updated = append(result.Updated, displayName(e))
		}
	}
	return result
}

func displayName(e Entry) string {
	if e.Name != "" {
		return e.Name
	}
	if e.Server != nil {
		return e.Server.Address()
	}
	if e.Address != "" {
		return e.Address
	}
	return e.Scheme
}

// Decision says what an answer does to a group that already has records.
type Decision struct {
	// Apply: replace the group's records with the reconciled answer. Otherwise the working records stay.
	Apply bool
	// Notice is a reason code for the Сообщение подписки; "" when there is nothing to say.
	Notice string
}

// Notices of a decision.
const (
	NoticeFetchFailed    = "fetch-failed"
	NoticeDeviceBlocked  = "device-blocked"
	NoticeDeviceRequired = "device-required"
	NoticeDeviceLimit    = "device-limit"
	NoticeEmpty          = "empty"
	NoticePlaceholders   = "placeholders"
	NoticeUnsupported    = "unsupported"
)

// Decide keeps a group's working servers whenever the answer cannot replace them: a network error, an HTTP error, a
// device limit, an empty list, only placeholders, or nothing Crown can run. A group with nothing usable yet (a first
// import) takes what came, so the placeholders' messages show.
func Decide(old []Record, answer *Answer, err error) Decision {
	// Never import a refusal, even into an empty group.
	var fe *FetchError
	if errors.As(err, &fe) {
		switch {
		case fe.Kind == FailDeviceBlocked || fe.cause == errDeviceBlocked:
			return Decision{Notice: NoticeDeviceBlocked}
		case fe.Kind == FailDeviceRequired || fe.cause == errDeviceRequired:
			return Decision{Notice: NoticeDeviceRequired}
		}
	}
	hasWorking := false
	for _, r := range old {
		if r.Check().Available() {
			hasWorking = true
			break
		}
	}
	switch {
	case err != nil || answer == nil:
		if answer != nil && answer.Info.DeviceLimit {
			return Decision{Notice: NoticeDeviceLimit}
		}
		return Decision{Notice: NoticeFetchFailed}
	case answer.Info.DeviceLimit:
		return Decision{Apply: !hasWorking && len(answer.Entries) > 0, Notice: NoticeDeviceLimit}
	case len(answer.Entries) == 0:
		return Decision{Notice: NoticeEmpty}
	}
	placeholders := false
	for _, e := range answer.Entries {
		a := e.Check()
		if a.Available() {
			return Decision{Apply: true}
		}
		if a.Reason == ReasonPlaceholder {
			placeholders = true
		}
	}
	if placeholders {
		return Decision{Apply: !hasWorking, Notice: NoticePlaceholders}
	}
	return Decision{Apply: !hasWorking, Notice: NoticeUnsupported}
}

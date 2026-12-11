package api

import (
	"context"
	"errors"
	"time"

	"ThroneCore/crown/repair"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/connection"
	"ThroneCore/crown/telemetry/repairrun"
)

var errBadTrigger = errors.New("repair: the trigger is neither user nor remote")

// RepairRecordRun answers CrownRepairRecordRun (#109): the telemetry event repair_run of a run that ended. The verdict
// is the core's over the results (repair.Verdict), none for a stopped run. The subscriptions and the servers say what
// is own by the build's hosts (telemetry IsOwn): days_left only when every subscription is, a server's name only when
// its subscription is. The event is of the process ui, as the contract has it: the run is the client's. No URL goes to
// the log or an error.
func RepairRecordRun(_ context.Context, request *RepairRecordRunRequest) (*RepairRecordRunResponse, error) {
	trigger := request.GetTrigger()
	if trigger != repairrun.TriggerUser && trigger != repairrun.TriggerRemote {
		return nil, errBadTrigger
	}
	results, err := parseResults(request.GetResults())
	if err != nil {
		return nil, err
	}
	t := telemetry.Std()
	// Nothing to say of a run that did no step (Crown RepairRunEvent.record), nor while telemetry is off.
	if len(results) == 0 || !t.Enabled() {
		return &RepairRecordRunResponse{}, nil
	}
	run := repairrun.Run{Trigger: trigger, Results: results}
	if !request.GetStopped() {
		outcome := repair.Verdict(results)
		run.Verdict = &outcome
	}

	subscriptions := request.GetSubscriptions()
	urls := append([]string(nil), subscriptions...)
	for _, server := range request.GetServers() {
		if server.GetSubscription() != "" {
			urls = append(urls, server.GetSubscription())
		}
	}
	own := map[string]bool{}
	for i, isOwn := range t.IsOwn(urls) {
		own[urls[i]] = isOwn
	}
	run.SubscriptionsOwn = len(subscriptions) > 0
	for _, url := range subscriptions {
		run.SubscriptionsOwn = run.SubscriptionsOwn && own[url]
	}
	servers := map[int64]connection.Server{}
	for _, server := range request.GetServers() {
		if url := server.GetSubscription(); url != "" && own[url] {
			servers[server.GetId()] = connection.OwnServer(server.GetName())
		}
	}
	run.Server = func(id int64) connection.Server {
		if server, ok := servers[id]; ok {
			return server
		}
		return connection.Foreign
	}

	queued, err := t.EmitRecorded(telemetry.NewID(), telemetry.ProcessUI, repairrun.Type, repairrun.Fields(run), time.Time{})
	if err != nil {
		return nil, err
	}
	return &RepairRecordRunResponse{Queued: queued}, nil
}

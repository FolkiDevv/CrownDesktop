package api

import (
	"fmt"
	"maps"

	"ThroneCore/crown/repair"
)

// The results of «Починка» between the wire and the model (core/crown/repair). Every key the client sends goes
// through the model's Parse functions: an unknown one is refused, never passed on.

// parseResults reads the results of the steps done so far. A result says each step once; status client is the
// core's answer to CrownRepairCheck, never a result, and is refused.
func parseResults(results []*RepairStepResult) (repair.Results, error) {
	parsed := make(repair.Results, len(results))
	for _, result := range results {
		step, err := repair.ParseStep(result.GetStep())
		if err != nil {
			return nil, err
		}
		if _, ok := parsed[step]; ok {
			return nil, fmt.Errorf("repair: step %q twice in the results", step)
		}
		if parsed[step], err = parseResult(result); err != nil {
			return nil, fmt.Errorf("repair: step %q: %w", step, err)
		}
	}
	return parsed, nil
}

func parseResult(result *RepairStepResult) (repair.StepResult, error) {
	var parsed repair.StepResult
	var err error
	if parsed.Status, err = repair.ParseStatus(result.GetStatus()); err != nil {
		return parsed, err
	}
	if parsed.Status == repair.Client {
		return parsed, fmt.Errorf("status %q is no result", repair.Client)
	}
	if parsed.Findings, err = parseAll(result.GetFindings(), repair.ParseFinding); err != nil {
		return parsed, err
	}
	if parsed.Skip, err = parseOptional(result.GetSkip(), repair.ParseSkip); err != nil {
		return parsed, err
	}
	if parsed.Fix, err = parseOptional(result.GetFix(), repair.ParseFix); err != nil {
		return parsed, err
	}
	if parsed.UndoneFix, err = parseOptional(result.GetUndoneFix(), repair.ParseFix); err != nil {
		return parsed, err
	}
	if parsed.RolledBack, err = parseAll(result.GetRolledBack(), repair.ParseFix); err != nil {
		return parsed, err
	}
	if change := result.GetFixChange(); change != nil {
		parsed.FixChange = &repair.FixChange{Setting: change.GetSetting(), Before: change.GetBefore(), After: change.GetAfter()}
	}
	if values := result.GetValues(); len(values) > 0 {
		parsed.Values = maps.Clone(values)
	}
	if servers := result.GetServers(); servers != nil {
		parsed.Servers = &repair.ServersSummary{
			Total:              int(servers.GetTotal()),
			Answering:          int(servers.GetAnswering()),
			WhitelistTotal:     int(servers.GetWhitelistTotal()),
			WhitelistAnswering: int(servers.GetWhitelistAnswering()),
			ChosenID:           servers.GetChosenId(),
			CurrentAnswers:     servers.GetCurrentAnswers(),
		}
		if delays := servers.GetDelays(); len(delays) > 0 {
			parsed.Servers.Delays = make(map[int64]int, len(delays))
			for id, delay := range delays {
				parsed.Servers.Delays[id] = int(delay)
			}
		}
	}
	parsed.Note = result.GetNote()
	parsed.StartedAtMs = result.GetStartedAtMs()
	parsed.ElapsedMs = result.GetElapsedMs()
	return parsed, nil
}

// parseOptional parses key, "" for none.
func parseOptional[T ~string](key string, parse func(string) (T, error)) (T, error) {
	if key == "" {
		return "", nil
	}
	return parse(key)
}

func parseAll[T ~string](keys []string, parse func(string) (T, error)) ([]T, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	parsed := make([]T, 0, len(keys))
	for _, key := range keys {
		v, err := parse(key)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, v)
	}
	return parsed, nil
}

// stepResultMessage is the core's result of step for the wire.
func stepResultMessage(step repair.Step, result repair.StepResult) *RepairStepResult {
	message := &RepairStepResult{
		Step:        string(step),
		Status:      string(result.Status),
		Findings:    keys(result.Findings),
		Skip:        string(result.Skip),
		Fix:         string(result.Fix),
		UndoneFix:   string(result.UndoneFix),
		RolledBack:  keys(result.RolledBack),
		Note:        result.Note,
		StartedAtMs: result.StartedAtMs,
		ElapsedMs:   result.ElapsedMs,
	}
	if len(result.Values) > 0 {
		message.Values = maps.Clone(result.Values)
	}
	if change := result.FixChange; change != nil {
		message.FixChange = &RepairFixChange{Setting: change.Setting, Before: change.Before, After: change.After}
	}
	if servers := result.Servers; servers != nil {
		message.Servers = &RepairServers{
			Total:              int32(servers.Total),
			Answering:          int32(servers.Answering),
			WhitelistTotal:     int32(servers.WhitelistTotal),
			WhitelistAnswering: int32(servers.WhitelistAnswering),
			ChosenId:           servers.ChosenID,
			CurrentAnswers:     servers.CurrentAnswers,
		}
		if len(servers.Delays) > 0 {
			message.Servers.Delays = make(map[int64]int32, len(servers.Delays))
			for id, delay := range servers.Delays {
				message.Servers.Delays[id] = int32(delay)
			}
		}
	}
	return message
}

func keys[T ~string](values []T) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

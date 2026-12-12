package api

import (
	"context"
	"runtime"

	"ThroneCore/crown/routing"
)

// GetRoutingServices answers CrownGetRoutingServices: the list in effect for the core's OS, which is the client's.
func GetRoutingServices(_ context.Context, _ *GetRoutingServicesRequest) (*GetRoutingServicesResponse, error) {
	return routingServicesResponse(RoutingServices().ForOS(runtime.GOOS)), nil
}

func routingServicesResponse(list routing.List) *GetRoutingServicesResponse {
	response := &GetRoutingServicesResponse{Version: int32(list.Version)}
	for _, group := range list.Groups {
		response.Groups = append(response.Groups, &RoutingGroup{Id: group.ID, Title: group.Title, Subtitle: group.Subtitle})
	}
	for _, service := range list.Services {
		out := &RoutingService{
			Id:               service.ID,
			Group:            service.Group,
			Title:            service.Title,
			Subtitle:         service.Subtitle,
			DefaultDirection: string(service.Default),
		}
		for _, rule := range service.Rules {
			r := &RoutingRule{FixedDirection: string(rule.Fixed)}
			for _, set := range rule.RuleSets {
				r.RuleSets = append(r.RuleSets, &RoutingRuleSet{ListName: set.ListName(), Url: set.URL()})
			}
			// ForOS kept one OS's names only, so the other lists are empty.
			r.ProcessNames = append(append(append(r.ProcessNames, rule.Processes.Windows...), rule.Processes.Linux...), rule.Processes.MacOS...)
			out.Rules = append(out.Rules, r)
		}
		response.Services = append(response.Services, out)
	}
	return response
}

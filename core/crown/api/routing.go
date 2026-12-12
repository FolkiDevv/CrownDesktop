package api

import (
	"context"
	"runtime"

	"ThroneCore/crown/routing"
)

// GetRoutingServices answers CrownGetRoutingServices: the list in effect for the core's OS, which is the client's.
func GetRoutingServices(_ context.Context, _ *GetRoutingServicesRequest) (*GetRoutingServicesResponse, error) {
	return routingServicesResponse(RoutingServices(), runtime.GOOS), nil
}

// routingServicesResponse is list as the client on goos sees it (routing.List.ForOS).
func routingServicesResponse(list routing.List, goos string) *GetRoutingServicesResponse {
	list = list.ForOS(goos)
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
			r.ProcessNames = rule.Processes.For(goos)
			out.Rules = append(out.Rules, r)
		}
		response.Services = append(response.Services, out)
	}
	return response
}

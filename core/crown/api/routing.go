package api

import (
	"context"
	"runtime"
	"slices"
	"strings"

	"ThroneCore/crown/routing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/service"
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

// QueryRoutingState answers CrownQueryRoutingState.
func QueryRoutingState(_ context.Context, _ *QueryRoutingStateRequest) (*RoutingState, error) {
	wiringAccess.Lock()
	box, sets := coreBox, coreOptionalSets
	wiringAccess.Unlock()
	return &RoutingState{UnavailableServices: unavailableServices(box, sets, RoutingServices())}, nil
}

// unavailableServices are the services of sets (routing.MarkOptional) with a rule set that the core of box has never
// loaded: no cached copy and no download yet. In the order of list; a service the list no longer has goes last.
func unavailableServices(box context.Context, sets map[string][]string, list routing.List) []string {
	if box == nil || len(sets) == 0 {
		return nil
	}
	router := service.FromContext[adapter.Router](box)
	if router == nil {
		return nil
	}
	var ids []string
	for tag, services := range sets {
		set, loaded := router.RuleSet(tag)
		if !loaded {
			continue
		}
		if updatable, ok := set.(adapter.UpdatableRuleSet); !ok || !updatable.LastUpdated().IsZero() {
			continue
		}
		for _, id := range services {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	order := func(id string) int {
		if at := slices.IndexFunc(list.Services, func(s routing.Service) bool { return s.ID == id }); at >= 0 {
			return at
		}
		return len(list.Services)
	}
	slices.SortFunc(ids, func(a, b string) int {
		if byList := order(a) - order(b); byList != 0 {
			return byList
		}
		return strings.Compare(a, b)
	})
	return ids
}

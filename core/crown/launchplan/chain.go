package launchplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// ChainServer is a local chain (include/configs/outbounds/chain.h) with its dependencies given explicitly: the
// caller passes every record the chain links to, and the package looks nothing up elsewhere. Its row is
// LaunchChecked: Checked builds it, Plan and CanLaunch do not yet.
type ChainServer struct {
	// ID is the chain's own profile ID: a hop that leads back to it is a cycle.
	ID int
	// Hops are profile IDs in the order of the chain editor: the first hop dials the network, the last one is the
	// exit that reaches the destination.
	Hops []int
	// Profiles resolve the IDs of Hops. A nested ChainServer is refused, as Qt refuses a chain in a chain.
	Profiles map[int]Server
}

// TypeID is the registry row of the server.
func (ChainServer) TypeID() string { return "chain" }

// build is never called for a chain: assemble takes its hops.
func (ChainServer) build(uint16) (any, error) {
	return nil, refuse(CodeConflict, "hops", "a chain is not one outbound")
}

// The hop tags of the Qt generator: the exit is proxy, the hop under it config-1, then config-2 (hopTag with
// tags::mainChainPrefix in generate_chain.cpp).
const chainPrefix = "config"

// hops is buildSingboxChain of Qt for a chain of sing-box hops. Qt walks the list from the exit (it reverses
// chain->list): hop i gets the detour of hop i+1, and the first hop of the editor dials the network.
func (c ChainServer) hops(localPort uint16, gate func(string) error) (outbounds, endpoints []any, err error) {
	if len(c.Hops) == 0 {
		return nil, nil, refuse(CodeDependency, "hops", "the chain has no hops")
	}
	if err := c.checkCycle(); err != nil {
		return nil, nil, err
	}
	count := len(c.Hops)
	for index := 0; index < count; index++ {
		position := count - 1 - index // in the editor's order
		id := c.Hops[position]
		field := "hops[" + strconv.Itoa(position) + "]"
		hop, ok := c.Profiles[id]
		if !ok || hop == nil {
			return nil, nil, refuse(CodeDependency, field, "profile %d is not in the chain's dependencies", id)
		}
		if _, nested := hop.(ChainServer); nested {
			return nil, nil, refuse(CodeConflict, field, "a chain inside a chain")
		}
		if err := gate(hop.TypeID()); err != nil {
			return nil, nil, under(field, err)
		}
		built, err := hop.build(localPort)
		if err != nil {
			return nil, nil, under(field, err)
		}
		tag, detour := tagProxy, ""
		if index > 0 {
			tag = chainPrefix + "-" + strconv.Itoa(index)
		}
		if index < count-1 {
			detour = chainPrefix + "-" + strconv.Itoa(index+1)
		}
		object, err := retag(built, tag, detour)
		if err != nil {
			return nil, nil, err
		}
		if isEndpoint(hop) {
			endpoints = append(endpoints, object)
		} else {
			outbounds = append(outbounds, object)
		}
	}
	return outbounds, endpoints, nil
}

// checkCycle follows the chains among the dependencies and refuses a path that comes back to a chain on it. A
// missing ID is left to hops, which names the hop.
func (c ChainServer) checkCycle() error {
	onPath := map[int]bool{}
	var walk func(chain ChainServer) error
	walk = func(chain ChainServer) error {
		if onPath[chain.ID] {
			return refuse(CodeCycle, "hops", "chain %d leads back to itself", chain.ID)
		}
		onPath[chain.ID] = true
		defer delete(onPath, chain.ID)
		for _, id := range chain.Hops {
			if onPath[id] {
				return refuse(CodeCycle, "hops", "chain %d leads back to chain %d", chain.ID, id)
			}
			if next, ok := c.Profiles[id].(ChainServer); ok {
				next.ID = id
				if err := walk(next); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(c)
}

// under puts the hop's position in front of the field of an Error, so the UI can name the hop.
func under(field string, err error) error {
	var refused *Error
	if !errors.As(err, &refused) {
		return err
	}
	inner := *refused
	if inner.Field == "" || inner.Field == "type" {
		inner.Field = field
	} else {
		inner.Field = field + "." + inner.Field
	}
	return &inner
}

// retag writes the outbound with another tag and a detour, keeping its fields in their order.
func retag(outbound any, tag, detour string) (json.RawMessage, error) {
	raw, err := compactJSON(outbound)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("launchplan: an outbound is not an object")
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	write := func(key string, value []byte) error {
		name, err := compactJSON(key)
		if err != nil {
			return err
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
		return nil
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if key == "tag" {
			if value, err = compactJSON(tag); err != nil {
				return nil, err
			}
		}
		if key == "detour" {
			return nil, fmt.Errorf("launchplan: an outbound already has a detour")
		}
		if err := write(key, value); err != nil {
			return nil, err
		}
	}
	if detour != "" {
		value, err := compactJSON(detour)
		if err != nil {
			return nil, err
		}
		if err := write("detour", value); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// compactJSON is json.Marshal without HTML escapes, as the plan writes everything.
func compactJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

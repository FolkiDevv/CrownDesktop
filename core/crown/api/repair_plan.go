package api

import (
	"context"

	"ThroneCore/crown/repair"
)

func init() { repairPlan = RepairPlan }

// RepairPlan answers CrownRepairPlan: the steps in the order they run and who runs each (repair.Order, repair.OwnerOf).
func RepairPlan(context.Context, *RepairPlanRequest) (*RepairPlanResponse, error) {
	order := repair.Order()
	steps := make([]*RepairPlanStep, len(order))
	for i, step := range order {
		steps[i] = &RepairPlanStep{Step: string(step), Owner: string(repair.OwnerOf(step))}
	}
	return &RepairPlanResponse{Steps: steps}, nil
}

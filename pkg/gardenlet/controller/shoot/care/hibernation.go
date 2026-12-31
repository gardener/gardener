// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package care

import (
	"time"

	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	timewindowutils "github.com/gardener/gardener/pkg/apis/utils/timewindow"
	hibernationutils "github.com/gardener/gardener/pkg/utils/hibernation"
)

// MaintenanceHibernationState describes why a shoot might be hibernated during its next maintenance window.
type MaintenanceHibernationState int

const (
	// MaintenanceWindowAwake indicates the shoot will be awake during the next maintenance window.
	MaintenanceWindowAwake MaintenanceHibernationState = iota
	// MaintenanceWindowHibernatedNoWakeUp indicates the shoot is hibernated and no wake-up is scheduled
	// before the next maintenance window.
	MaintenanceWindowHibernatedNoWakeUp
	// MaintenanceWindowHibernatedBySchedule indicates a hibernation schedule causes the shoot to be
	// hibernated during the next maintenance window.
	MaintenanceWindowHibernatedBySchedule
)

// ShootHibernationStateDuringNextMaintenanceWindow returns a MaintenanceHibernationState describing whether and why
// the shoot could be hibernated during its next maintenance window. Since Gardener only guarantees that maintenance
// starts at some point within the window (not at its beginning), we compare against the end of the window — if a
// hibernation event falls before the window closes, maintenance may never run. It only checks the very next
// hibernation and wake-up events, so it may report MaintenanceWindowAwake even if the shoot will be hibernated
// during the next maintenance window.
func ShootHibernationStateDuringNextMaintenanceWindow(shoot *gardencorev1beta1.Shoot, now time.Time) MaintenanceHibernationState {
	if shoot.Spec.Maintenance == nil || shoot.Spec.Maintenance.TimeWindow == nil {
		return MaintenanceWindowAwake
	}

	maintenanceWindow, err := timewindowutils.ParseMaintenanceTimeWindow(shoot.Spec.Maintenance.TimeWindow.Begin, shoot.Spec.Maintenance.TimeWindow.End)
	if err != nil {
		return MaintenanceWindowAwake
	}
	nextMaintenanceBegin := maintenanceWindow.AdjustedBegin(now)
	if !nextMaintenanceBegin.After(now) {
		nextMaintenanceBegin = nextMaintenanceBegin.AddDate(0, 0, 1)
	}
	nextMaintenanceEnd := maintenanceWindow.AdjustedEnd(now)
	if !nextMaintenanceEnd.After(nextMaintenanceBegin) {
		nextMaintenanceEnd = nextMaintenanceEnd.AddDate(0, 0, 1)
	}

	nextHibernateTime, nextWakeUpTime, err := parseNextHibernationEvents(shoot, now)
	if err != nil {
		return MaintenanceWindowAwake
	}

	if shoot.Status.IsHibernated {
		if nextWakeUpTime == nil {
			return MaintenanceWindowHibernatedNoWakeUp // never wakes up
		}
		if nextWakeUpTime.After(nextMaintenanceBegin) {
			return MaintenanceWindowHibernatedBySchedule // wakes up too late
		}

		if nextHibernateTime != nil &&
			nextHibernateTime.After(*nextWakeUpTime) &&
			nextHibernateTime.Before(nextMaintenanceEnd) {
			return MaintenanceWindowHibernatedBySchedule // wakes up but re-hibernates before window ends
		}
		return MaintenanceWindowAwake
	}

	if nextHibernateTime == nil || nextHibernateTime.After(nextMaintenanceEnd) {
		return MaintenanceWindowAwake // stays awake all the way to maintenance
	}

	if nextWakeUpTime == nil ||
		nextWakeUpTime.Before(*nextHibernateTime) ||
		nextWakeUpTime.After(nextMaintenanceBegin) {
		return MaintenanceWindowHibernatedBySchedule
	}
	return MaintenanceWindowAwake
}

func parseNextHibernationEvents(shoot *gardencorev1beta1.Shoot, now time.Time) (nextHibernateTime *time.Time, nextWakeUpTime *time.Time, err error) {
	if shoot.Spec.Hibernation == nil || len(shoot.Spec.Hibernation.Schedules) == 0 {
		return nil, nil, nil
	}
	schedules, err := hibernationutils.Parse(shoot.Spec.Hibernation.Schedules)
	if err != nil {
		return nil, nil, err
	}

	for _, s := range schedules {
		t := s.Next(now)
		switch s.Operation {
		case hibernationutils.Hibernate:
			if nextHibernateTime == nil || t.Before(*nextHibernateTime) {
				nextHibernateTime = &t
			}
		case hibernationutils.WakeUp:
			if nextWakeUpTime == nil || t.Before(*nextWakeUpTime) {
				nextWakeUpTime = &t
			}
		}
	}
	return nextHibernateTime, nextWakeUpTime, nil
}

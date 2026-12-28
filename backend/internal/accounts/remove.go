package accounts

import (
	"fmt"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/models"
)

// TeamPlan is what happens to one team of a user that an administrator deletes.
type TeamPlan struct {
	ID         int64
	Name, Role string
	Action     string // delete, transfer, leave, or blocked with the reason in Problem.
	Problem    string
	Servers    []string // Of a deleted team.
	Resources  []string
}

const (
	DeletesTeam   = "delete"
	TransfersTeam = "transfer"
	LeavesTeam    = "leave"
	BlockedByTeam = "blocked"
)

// PlanRemoval is DeleteUserTeams::getTeamsPreview() with the servers and resources of the teams that are deleted. PHP also
// deletes the servers of a team with other members when the user is one of its admins.
func PlanRemoval(u *apiwrite.Unit, user int64) ([]TeamPlan, error) {
	list, err := memberships(u, user)
	if err != nil {
		return nil, err
	}
	var plans []TeamPlan
	for _, m := range list {
		plan := TeamPlan{ID: m.team, Name: m.name, Role: m.role, Action: LeavesTeam}
		switch {
		case m.team == 0 && m.alone:
			plan.Action, plan.Problem = BlockedByTeam, "The user is the only member of the root team."
		case m.team == 0:
		case m.alone:
			plan.Action = DeletesTeam
			if err := plan.contents(u); err != nil {
				return nil, err
			}
		case m.role != "owner":
		case m.owners > 0:
			paid, err := paysAlone(u, m.team)
			if err != nil {
				return nil, err
			}
			if paid {
				plan.Action, plan.Problem = BlockedByTeam, "The team has an active Stripe subscription and other owners. Cancel the subscription, or move it to the payment method of another owner."
			}
		case m.admins > 0:
			plan.Action = TransfersTeam
		default:
			plan.Action, plan.Problem = BlockedByTeam, "The team has only members without admin rights. Make another member an admin or owner, or remove the members."
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

func (p *TeamPlan) contents(u *apiwrite.Unit) error {
	list, err := models.List[models.Server](u.Ctx, "id", "team_id=$1", p.ID)
	if err != nil {
		return err
	}
	for _, server := range list {
		ip, err := models.Get(u.Ctx, server, "ip")
		if err != nil {
			return err
		}
		p.Servers = append(p.Servers, fmt.Sprintf("%s (%s)", server.Name, ip))
		resources, err := servers.Resources(u, server.ID, nil)
		if err != nil {
			return err
		}
		for _, r := range resources {
			record, err := u.Load(r.Kind, "id=$1", r.ID)
			if err != nil {
				return err
			}
			if record != nil {
				p.Resources = append(p.Resources, fmt.Sprintf("%s %s (%s)", r.Kind, record.Text("name"), record.UUID()))
			}
		}
	}
	return nil
}

// Remove deletes a user as an administrator does: with the teams that have no other user and everything in them. Nothing runs
// on the servers.
func Remove(u *apiwrite.Unit, id int64) error {
	user, err := models.Load[models.User](u.Ctx, "id=$1", id)
	if err != nil {
		return err
	}
	if user == nil {
		return Refusal("The user is gone.")
	}
	plans, err := PlanRemoval(u, id)
	if err != nil {
		return err
	}
	for _, plan := range plans {
		if plan.Action == BlockedByTeam {
			return Refusal(plan.Problem)
		}
	}
	for _, plan := range plans {
		if plan.Action == DeletesTeam {
			if _, err := DeleteTeam(u, plan.ID, false); err != nil {
				return err
			}
		}
	}
	teams, err := memberships(u, id)
	if err != nil {
		return err
	}
	for _, step := range []teamStep{transfer, leave} {
		if err := leaveAfter(u, teams, step, id); err != nil {
			return err
		}
	}
	if err := models.Refresh(u.Ctx, user); err != nil {
		return err
	}
	return DeleteTeamless(u, user)
}

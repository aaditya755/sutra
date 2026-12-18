package api

import "slices"

const RoleViewer = "viewer"

// AccessRole grants only the named actions on the intersection of two exact lists.
type AccessRole struct {
	Name          string   `json:"name"`
	Permissions   []string `json:"permissions"`
	Queues        []string `json:"queues"`
	WorkflowTypes []string `json:"workflow_types"`
}

func (p *AccessRole) Grants(action string) bool {
	return p != nil && slices.Contains(p.Permissions, action)
}

func (p *AccessRole) Matches(queue, typ string) bool {
	return p != nil && slices.Contains(p.Queues, queue) && slices.Contains(p.WorkflowTypes, typ)
}

package authz

const (
	ResourceSupportTicket = "support_ticket"
	ResourceInvoice       = "invoice"
)

var (
	SupportTicketRead  = Permission{Resource: ResourceSupportTicket, Action: ActionRead}
	SupportTicketWrite = Permission{Resource: ResourceSupportTicket, Action: ActionWrite}
	InvoiceRead        = Permission{Resource: ResourceInvoice, Action: ActionRead}
	InvoiceWrite       = Permission{Resource: ResourceInvoice, Action: ActionWrite}
)

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceSupportTicket,
		LabelKey: "Support Tickets",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "View support tickets",
				DescriptionKey: "View every user's support tickets and messages.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Reply to support tickets",
				DescriptionKey: "Reply to tickets and change their status.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceInvoice,
		LabelKey: "Invoices",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "View invoice requests",
				DescriptionKey: "View every user's invoice requests.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Review invoice requests",
				DescriptionKey: "Approve or reject invoice requests.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
		},
	})
}

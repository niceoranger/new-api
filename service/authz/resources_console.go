package authz

const (
	ResourceSupportTicket = "support_ticket"
	ResourceInvoice       = "invoice"
	ResourceTopUp         = "topup"
)

var (
	SupportTicketRead  = Permission{Resource: ResourceSupportTicket, Action: ActionRead}
	SupportTicketWrite = Permission{Resource: ResourceSupportTicket, Action: ActionWrite}
	InvoiceRead        = Permission{Resource: ResourceInvoice, Action: ActionRead}
	InvoiceWrite       = Permission{Resource: ResourceInvoice, Action: ActionWrite}
	TopUpRead          = Permission{Resource: ResourceTopUp, Action: ActionRead}
	TopUpRefund        = Permission{Resource: ResourceTopUp, Action: ActionWrite}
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
		Resource: ResourceTopUp,
		LabelKey: "Top-up orders",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "View top-up orders",
				DescriptionKey: "View every user's top-up orders.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Refund and complete top-up orders",
				DescriptionKey: "Record an offline refund, or complete an unpaid order by hand. Both change the user's balance.",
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

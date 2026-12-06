package services

// scopeMeanings says what each service scope lets a tool do.
var scopeMeanings = map[string]string{
	ScopeLineItem:         "Read, add, change and delete the course's line items: its gradebook columns.",
	ScopeLineItemReadOnly: "Read the course's line items.",
	ScopeResultReadOnly:   "Read the results in a line item: each learner's current grade.",
	ScopeScore:            "Post scores to a line item.",
	ScopeMemberships:      "Read the course's roster, with each member's roles.",
}

// ScopeMeaning says in words what a scope lets a tool do; it is empty for a
// scope Greenroom does not serve.
func ScopeMeaning(uri string) string { return scopeMeanings[uri] }

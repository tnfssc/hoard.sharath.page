package mail

import "fmt"

// ResetMessage asks the user to choose a new password through link. The
// link carries the token in its fragment, so it never reaches server logs.
func ResetMessage(to, link string, ttlMinutes int) Message {
	return Message{
		To:      to,
		Subject: "Reset your Hoard password",
		Body: fmt.Sprintf(`Someone asked to reset the password for this Hoard account.

Choose a new password here:

%s

The link works once and expires in %d minutes. If you did not ask for this,
ignore this email. Your password stays the same.
`, link, ttlMinutes),
	}
}

// InviteMessage invites to into an organization. Sent when SMTP is on; the
// invite link is also shown to the admin who created it.
func InviteMessage(to, link, orgName, role string) Message {
	orgName = oneLine(orgName)
	return Message{
		To:      to,
		Subject: fmt.Sprintf("You're invited to %s on Hoard", orgName),
		Body: fmt.Sprintf(`You were invited to join %s on Hoard as %s.

Accept the invitation here:

%s

The link expires in 7 days. If you were not expecting this, ignore this email.
`, orgName, role, link),
	}
}

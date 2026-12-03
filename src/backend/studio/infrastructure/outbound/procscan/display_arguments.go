package procscan

import "strings"

// displayArguments preserves OS argument boundaries as a JSON array. It is
// diagnostic display data only: execution and process authorization never use it.
func displayArguments(arguments []string) []string {
	if len(arguments) == 0 {
		return nil
	}
	result := append([]string(nil), arguments...)
	redactNext := false
	for index, argument := range arguments {
		flag, _, inline := strings.Cut(argument, "=")
		sensitive := sensitiveFlag(flag)
		if redactNext {
			result[index] = "[redacted]"
			redactNext = sensitive && !inline
			continue
		}
		if !sensitive {
			continue
		}
		if inline {
			result[index] = flag + "=[redacted]"
		} else {
			redactNext = true
		}
	}
	return result
}

func sensitiveFlag(flag string) bool {
	if !strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "/") {
		return false
	}
	name := strings.ToLower(strings.TrimLeft(flag, "-/"))
	name = strings.NewReplacer("-", "", "_", "").Replace(name)
	switch name {
	case "apikey", "apitoken", "token", "password", "passwd", "secret", "authorization", "accesstoken", "refreshtoken", "clientsecret", "credential", "credentials":
		return true
	default:
		return false
	}
}

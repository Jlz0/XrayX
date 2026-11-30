package limiter

import (
	"fmt"
	"strconv"
	"strings"
)

// userKeySeparator is the separator of the unified user key.
const userKeySeparator = "|"

// BuildUserKey builds the canonical user key in the form "tag|email|uid".
//
// The very same string is used as protocol.User.Email by the controller, and it
// is the primary key of the per-user limit table, the rate limit bucket table,
// the online device table and the audit rule results. Keeping a single builder
// here removes the duplicated "tag|email|uid" formatting that used to be
// scattered across the limiter, the rule manager and the dispatcher.
func BuildUserKey(tag, email string, uid int) string {
	return tag + userKeySeparator + email + userKeySeparator + strconv.Itoa(uid)
}

// ParseUserKey splits a user key into tag, email and uid. The email part itself
// may contain the separator, therefore only the first and the last separator
// are used as field boundaries.
func ParseUserKey(userKey string) (tag, email string, uid int, err error) {
	first := strings.Index(userKey, userKeySeparator)
	last := strings.LastIndex(userKey, userKeySeparator)
	if first < 0 || last <= first {
		return "", "", 0, fmt.Errorf("invalid user key %q: want tag|email|uid", userKey)
	}
	uid, err = strconv.Atoi(userKey[last+1:])
	if err != nil {
		return "", "", 0, fmt.Errorf("invalid user key %q: %w", userKey, err)
	}
	if uid < 0 {
		return "", "", 0, fmt.Errorf("invalid user key %q: negative uid", userKey)
	}
	return userKey[:first], userKey[first+1 : last], uid, nil
}

// ParseUserKeyUID parses only the uid part of a user key.
func ParseUserKeyUID(userKey string) (int, error) {
	_, _, uid, err := ParseUserKey(userKey)
	return uid, err
}

package main

import "strings"

func maskDatabaseURL(url string) string {
	if i := strings.Index(url, "@"); i > 0 {
		schemeEnd := strings.Index(url, "://")
		if schemeEnd > 0 && strings.Contains(url[schemeEnd+3:i], ":") {
			return url[:schemeEnd+3] + "***:***" + url[i:]
		}
	}
	return url
}

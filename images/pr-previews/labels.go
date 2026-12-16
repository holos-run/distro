package main

import (
	"bufio"
	"strconv"
	"strings"
)

// Labels of a preview stack.
const (
	labelPR        = "pr"
	labelAuthor    = "author"
	labelDeveloper = "developer"
	labelHeadSHA   = "head-sha"
	labelManagedBy = "managed-by"

	// managedBy is the value of labelManagedBy on every stack the
	// controller makes, which the resync lists.
	managedBy = "pr-previews"
)

// developer is the name on the first line of body that reads
// "Developer: <name>", or empty. The key is matched without regard to case.
func developer(body string) string {
	s := bufio.NewScanner(strings.NewReader(body))
	for s.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(s.Text()), ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "developer") {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// labelValue makes v a valid Kubernetes label value, which the Holos API
// asks of a label: at most 63 characters of letters, digits, '-', '_' and
// '.', starting and ending with a letter or digit. Any other character
// becomes '-'. It may return empty, which means no label.
func labelValue(v string) string {
	b := []byte(v)
	for i, c := range b {
		if !isAlnum(c) && c != '-' && c != '_' && c != '.' {
			b[i] = '-'
		}
	}
	if len(b) > 63 {
		b = b[:63]
	}
	start, end := 0, len(b)
	for start < end && !isAlnum(b[start]) {
		start++
	}
	for end > start && !isAlnum(b[end-1]) {
		end--
	}
	return string(b[start:end])
}

func isAlnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// stackLabels are the labels of pull request n's stack.
func stackLabels(n int, author, body, sha string) map[string]string {
	l := map[string]string{
		labelPR:        strconv.Itoa(n),
		labelHeadSHA:   labelValue(sha),
		labelManagedBy: managedBy,
	}
	if v := labelValue(author); v != "" {
		l[labelAuthor] = v
	}
	if v := labelValue(developer(body)); v != "" {
		l[labelDeveloper] = v
	}
	return l
}

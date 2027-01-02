package moderation

import "testing"

func TestParseReference(t *testing.T) {
	const (
		host   = "hub.example.com"
		handle = "abcde000-0123456789a"
		postID = "0123456789abcdefghij0123456789abcdefghij"
		reply  = "abcdefghij0123456789abcdefghij0123456789"
	)
	base := "https://" + host
	for _, test := range []struct {
		value string
		want  reference
	}{
		{base + "/u/" + handle, reference{kind: referenceProfile, address: handle}},
		{base + "/u/jane-doe/", reference{kind: referenceProfile, address: "jane-doe"}},
		{"http://HUB.example.com/u/jane-doe?x=1#y",
			reference{kind: referenceProfile, address: "jane-doe"}},
		{" " + handle + " ", reference{kind: referenceProfile, address: handle}},
		{"Jane-Doe", reference{kind: referenceProfile, address: "jane-doe"}},
		{base + "/u/jane-doe/posts/" + postID,
			reference{kind: referencePost, address: "jane-doe", postID: postID}},
		{base + "/u/jane-doe/posts/" + postID + "/replies/" + reply,
			reference{
				kind: referenceReply, address: "jane-doe",
				postID: postID, replyID: reply,
			}},
		{base + "/u/jane-doe/articles/my-title",
			reference{kind: referenceArticle, address: "jane-doe", slug: "my-title"}},
		{base + "/u/jane-doe/articles/%E0%AE%A4%E0%AE%AE%E0%AE%BF%E0%AE%B4%E0%AF%8D",
			reference{kind: referenceArticle, address: "jane-doe", slug: "தமிழ்"}},
		{base + "/u/jane-doe/articles/my-title/replies/" + reply,
			reference{kind: referenceReply, address: "jane-doe", replyID: reply}},
		{base + "/org/acme.example",
			reference{kind: referenceOrg, domain: "acme.example"}},
		{"ACME.example", reference{kind: referenceOrg, domain: "acme.example"}},
		{base + "/org/acme.example/openings/12",
			reference{kind: referenceOpening, domain: "acme.example", openingNumber: 12}},
	} {
		got, ok := parseReference(test.value, host)
		if !ok || got != test.want {
			t.Errorf("parseReference(%q) = %+v, %v; want %+v", test.value, got, ok, test.want)
		}
	}
	for _, value := range []string{
		"https://other.example.com/u/jane-doe",
		"https://hub.example.com.evil.test/u/jane-doe",
		"https://hub.example.com:8443/u/jane-doe",
		"https://user@hub.example.com/u/jane-doe",
		"ftp://hub.example.com/u/jane-doe",
		"hub.example.com/u/jane-doe",
		base,
		base + "/u",
		base + "/openings",
		base + "/u/jane-doe/posts",
		base + "/u/jane-doe/posts/short",
		base + "/u/jane-doe/likes/" + postID,
		base + "/u/jane-doe/posts/" + postID + "/replies/short",
		base + "/u/jane-doe/posts/" + postID + "/quotes/" + reply,
		base + "/org/acme.example/openings/0",
		base + "/org/acme.example/openings/x",
		base + "/org/acme.example/openings/12/apply",
		base + "/org/not a domain",
		"not a reference", "a", "--", "",
	} {
		if got, ok := parseReference(value, host); ok {
			t.Errorf("parseReference(%q) = %+v, want refusal", value, got)
		}
	}
}

func TestParseReferenceWithPort(t *testing.T) {
	got, ok := parseReference("http://localhost:3000/u/jane-doe", "localhost:3000")
	if !ok || got.address != "jane-doe" {
		t.Fatalf("got %+v, %v", got, ok)
	}
}

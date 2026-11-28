package posts

import (
	"reflect"
	"testing"

	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
)

func hubHandle(handle string) hubspec.HubHandle { return hubspec.HubHandle(handle) }

func postBy(handle string, embedded string) postsspec.Post {
	post := postsspec.Post{Owner: postsspec.PostOwner{Handle: hubHandle(handle)}}
	if embedded != "" {
		post.Embed = &postsspec.PostEmbed{
			State: postsspec.EmbedPost,
			Post: &postsspec.EmbeddedPost{
				Owner: postsspec.PostOwner{Handle: hubHandle(embedded)},
			},
		}
	}
	return post
}

func TestOwnerHandlesListsEachOwnerOnceInPageOrder(t *testing.T) {
	t.Parallel()
	posts := []postsspec.Post{
		postBy("alice", ""), postBy("bob", "alice"), postBy("alice", "carol"),
	}
	if got, want := ownerHandles(posts), []string{"alice", "bob", "carol"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("handles = %v, want %v", got, want)
	}
	if got := ownerHandles(nil); len(got) != 0 {
		t.Fatalf("empty page = %v", got)
	}
}

func TestSetBlockedOwnersMarksPostsAndTheirEmbeds(t *testing.T) {
	t.Parallel()
	posts := []postsspec.Post{
		postBy("alice", ""), postBy("bob", "alice"), postBy("carol", "bob"),
	}
	setBlockedOwners(posts, map[string]bool{"alice": true})
	if !posts[0].BlockedByOwner || posts[1].BlockedByOwner || posts[2].BlockedByOwner {
		t.Fatalf("posts = %+v", posts)
	}
	if !posts[1].Embed.Post.BlockedByOwner || posts[2].Embed.Post.BlockedByOwner {
		t.Fatalf("embeds = %+v %+v", posts[1].Embed.Post, posts[2].Embed.Post)
	}
}

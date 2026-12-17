// Package names generates agent names as a random adjective + person name.
//
// The word bank is curated for Agent Groups: adjectives are ordinary English
// adjectives, person names are given names/nicknames. Both are lowercase,
// slug-safe words. The same bank is mirrored by the prototype generator
// (the Stage 1 prototype generator; prototype removed by M11) until a shared
// generated artifact exists.
package names

var adjectives = []string{
	"able", "bold", "brave", "bright", "calm", "careful", "cheerful", "clever",
	"cool", "curious", "dapper", "dear", "decent", "eager", "fair", "fancy",
	"fast", "fine", "frank", "friendly", "funny", "gentle", "glad", "grand",
	"happy", "honest", "humble", "jolly", "keen", "kind", "lively", "lucky",
	"mellow", "merry", "neat", "nice", "noble", "old", "patient", "plain",
	"polite", "precise", "proud", "quick", "quiet", "quirky", "rapid", "ready",
	"safe", "sharp", "silly", "smart", "solid", "steady", "sunny", "swift",
	"tidy", "thoughtful", "upbeat", "vivid", "warm", "wise", "witty", "young",
}

var personNames = []string{
	"alice", "amelia", "arthur", "ava", "ben", "bella", "carol", "charlie",
	"clara", "daniel", "david", "diana", "edward", "ella", "emma", "ethan",
	"eva", "felix", "fiona", "frank", "george", "grace", "hana", "harry",
	"hazel", "henry", "hugo", "humpy", "iris", "jack", "james", "jane",
	"jason", "julia", "kai", "kate", "kevin", "laura", "leo", "liam",
	"lily", "lucas", "lucy", "maria", "mason", "mia", "nina", "noah",
	"nora", "oliver", "olivia", "oscar", "owen", "paul", "peter", "rose",
	"ruby", "ryan", "sam", "sara", "sophie", "stella", "thomas", "victor",
	"violet", "william", "zoe",
}

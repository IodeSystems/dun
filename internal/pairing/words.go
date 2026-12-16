// The pairing code words; desk/src/relay/words.ts holds the same list (a
// test in pairing_test.go checks the two agree).

package pairing

// codeWords are the code words: 256, so each is 8 bits of the code.
var codeWords = [256]string{
	"acorn", "adobe", "agent", "alarm", "album", "alpine", "amber", "anchor",
	"angle", "ankle", "apple", "apron", "arcade", "arch", "arena", "armor",
	"arrow", "aspen", "atlas", "attic", "autumn", "avocado", "badge", "bagel",
	"bakery", "ballad", "bamboo", "banjo", "banner", "barley", "barrel",
	"basil", "basket", "beacon", "beaver", "bench", "berry", "bicycle",
	"bison", "blanket", "blossom", "bonfire", "border", "bottle", "boulder",
	"bracket", "breeze", "brick", "bridge", "bronze", "brook", "bubble",
	"bucket", "buffalo", "bugle", "bundle", "butter", "button", "cabin",
	"cactus", "camera", "candle", "canoe", "canyon", "carbon", "carpet",
	"castle", "cedar", "cello", "chalk", "channel", "cherry", "chimney",
	"cinema", "circle", "citrus", "clover", "cobalt", "coconut", "comet",
	"compass", "copper", "coral", "cotton", "cradle", "crayon", "cricket",
	"crystal", "cushion", "daisy", "dancer", "delta", "denim", "desert",
	"diamond", "dolphin", "domino", "donkey", "dragon", "drum", "eagle",
	"easel", "echo", "eclipse", "elbow", "ember", "emerald", "engine",
	"falcon", "feather", "fennel", "fiddle", "figure", "flannel", "flute",
	"forest", "fossil", "fountain", "fox", "galaxy", "garden", "garlic",
	"gazelle", "geyser", "ginger", "glacier", "globe", "goblet", "granite",
	"grape", "gravel", "guitar", "hammer", "harbor", "harvest", "hazel",
	"helmet", "hickory", "honey", "horizon", "hornet", "igloo", "island",
	"ivory", "jacket", "jaguar", "jasmine", "jelly", "jigsaw", "jungle",
	"kayak", "kettle", "kitten", "koala", "ladder", "lagoon", "lantern",
	"laptop", "lemon", "lilac", "linen", "lizard", "lobster", "locket",
	"magnet", "mango", "maple", "marble", "meadow", "melon", "meteor",
	"mirror", "mitten", "mosaic", "muffin", "museum", "napkin", "nectar",
	"needle", "nickel", "noodle", "nutmeg", "oasis", "ocean", "olive", "onion",
	"opal", "orbit", "orchid", "otter", "oyster", "paddle", "palace", "panda",
	"parrot", "pebble", "pepper", "piano", "pickle", "pillow", "pilot", "pine",
	"planet", "plum", "pocket", "pony", "prairie", "pretzel", "prism",
	"puzzle", "quail", "quartz", "quilt", "rabbit", "radar", "radish", "raven",
	"ribbon", "river", "rocket", "saddle", "salmon", "satin", "scarf",
	"shadow", "shell", "silver", "sketch", "sled", "spider", "spruce",
	"squash", "stamp", "statue", "sugar", "summit", "sunset", "swan", "tablet",
	"tango", "thistle", "thunder", "tiger", "timber", "toast", "tomato",
	"trumpet", "tulip", "tunnel", "turtle", "velvet", "violet", "walnut",
	"walrus", "whale", "willow",
}

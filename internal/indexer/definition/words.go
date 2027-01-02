package definition

import "regexp"

// The words that the format allows at a place. Another word would be ignored later, or
// mean something that nobody checked, so the file is refused.
var (
	siteTypes      = []string{"public", "semi-private", "private"}
	requestMethods = []string{"get", "post"}
	// A login without a method is a form.
	loginMethods = []string{"form", "get", "post", "cookie"}
	settingTypes = []string{
		"text", "password", "checkbox", "select", "info", "info_cookie", "info_flaresolverr", "info_useragent", "info_category_8000",
	}
	searchModes = map[string][]string{
		"search":       {"q"},
		"tv-search":    {"q", "season", "ep", "imdbid", "tvdbid", "tmdbid", "tvmazeid", "traktid", "doubanid", "rid", "genre", "year"},
		"movie-search": {"q", "imdbid", "tmdbid", "traktid", "doubanid", "genre", "year"},
		"music-search": {"q", "album", "artist", "label", "track", "year", "genre"},
		"book-search":  {"q", "author", "title", "publisher", "year", "genre"},
	}
	// resultFields are the values of a result. A field with another name only helps to
	// make one of them, so a template must use it, or its name starts with "_".
	resultFields = []string{
		"title", "details", "comments", "download", "magnet", "infohash", "size", "date", "category", "categorydesc", "seeders", "leechers", "peers",
		"grabs", "files", "downloadvolumefactor", "uploadvolumefactor", "minimumratio", "minimumseedtime", "description", "poster", "banner",
		"genre", "year", "imdb", "imdbid", "tmdbid", "tvdbid", "rageid", "tvmazeid", "traktid", "doubanid", "author", "booktitle",
		"publisher", "artist", "album", "label", "track",
	}
	commonCategories = []string{
		"Console", "Console/3DS", "Console/NDS", "Console/Other", "Console/PS Vita", "Console/PS3", "Console/PS4", "Console/PSP", "Console/Wii",
		"Console/WiiU", "Console/Wiiware", "Console/XBox", "Console/XBox 360", "Console/XBox 360 DLC", "Console/XBox One",
		"Movies", "Movies/3D", "Movies/BluRay", "Movies/DVD", "Movies/Foreign", "Movies/HD", "Movies/Other", "Movies/SD", "Movies/UHD", "Movies/WEB-DL",
		"Audio", "Audio/Audiobook", "Audio/Foreign", "Audio/Lossless", "Audio/MP3", "Audio/Other", "Audio/Video",
		"PC", "PC/0day", "PC/Games", "PC/ISO", "PC/Mac", "PC/Mobile-Android", "PC/Mobile-Other", "PC/Mobile-iOS",
		"TV", "TV/Anime", "TV/Documentary", "TV/Foreign", "TV/HD", "TV/Other", "TV/SD", "TV/Sport", "TV/UHD", "TV/WEB-DL",
		"XXX", "XXX/DVD", "XXX/ImageSet", "XXX/Other", "XXX/Pack", "XXX/SD", "XXX/UHD", "XXX/WEB-DL", "XXX/WMV", "XXX/XviD", "XXX/x264",
		"Books", "Books/Comics", "Books/EBook", "Books/Foreign", "Books/Mags", "Books/Other", "Books/Technical",
		"Other", "Other/Hashed", "Other/Misc",
	}

	siteID       = regexp.MustCompile(`^[A-Za-z0-9][\w.-]{0,99}$`)
	languageCode = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Z]{2,4})?$`)
	fingerprint  = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)
	settingName  = regexp.MustCompile(`^[\w-]{1,60}$`)
	headerName   = regexp.MustCompile(`^[\w-]{1,60}$`)
)

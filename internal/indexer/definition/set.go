package definition

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxSetBytes limits the packed archive.
	MaxSetBytes         = 16 << 20
	maxUnpackedBytes    = 32 << 20
	maxSetEntries       = 5000
	maxLicenseBytes     = 64 << 10
	oldestFormat        = 11
	newestFormat        = 12
	maxLicenseLetters   = 100
	lettersOfAShortHash = 12
	// yearWithoutDate is the first year of the format. Tools that leave the dates out show it.
	yearWithoutDate = 1980
)

// Set is what one archive has: the definitions of a source at one version.
type Set struct {
	// Version is the commit that the archive names, or the start of SHA256.
	Version string
	SHA256  string
	// Date is the newest one in the archive, or zero.
	Date time.Time
	// License is the first line of the license file. It is empty when there is none.
	License string
	// Files are in the order of their IDs, and each ID is there once.
	Files []SetFile
}

// SetFile is one definition of a set.
type SetFile struct {
	// ID is the one of the site, or the name of a file that cannot be read.
	ID string
	// Name and Type are empty for a file that cannot be read.
	Name, Type string
	// Format is the version of the format, from the directory of the file.
	Format  int
	Content []byte
	// Problem says why Bloom cannot use the file. It is nil for a good one.
	Problem *Error
}

var (
	// A public set has a directory for each version of the format.
	formatPath = regexp.MustCompile(`(?:^|/)definitions/v(\d{1,4})/([^/]+)\.ya?ml$`)
	plainPath  = regexp.MustCompile(`(?:^|/)([^/.][^/]*)\.ya?ml$`)
	commitName = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// A license file is at the top, or in the one directory that GitHub adds.
	licensePath = regexp.MustCompile(`(?i)^(?:[^/]+/)?(?:LICENSE|LICENCE|COPYING)(?:\.\w+)?$`)
	entryHeader = []byte("PK\x01\x02")
)

// ReadSet reads an archive in memory and writes nothing to a disk. It checks the limits
// of a set before it unpacks anything. The error is an *Error, or the one of the context.
// A file that Bloom cannot use is in the set with its reason. Everything that is wrong
// with the archive itself refuses the whole set.
func ReadSet(ctx context.Context, archive []byte) (*Set, error) {
	entries, comment, problem := openArchive(archive)
	if problem != nil {
		return nil, problem
	}
	digest := sha256.Sum256(archive)
	set := &Set{SHA256: hex.EncodeToString(digest[:])}
	set.Version = set.SHA256[:lettersOfAShortHash]
	if commitName.MatchString(comment) {
		set.Version = comment
	}
	for _, entry := range entries {
		if entry.Modified.After(set.Date) && entry.Modified.Year() > yearWithoutDate {
			set.Date = entry.Modified.UTC()
		}
		if set.License == "" && licensePath.MatchString(entry.Name) {
			content, err := unpack(entry, maxLicenseBytes)
			if err != nil {
				return nil, err
			}
			set.License = firstLine(content)
		}
	}
	files, err := readFiles(ctx, entries)
	if err != nil {
		return nil, err
	}
	set.Files = files
	return set, nil
}

// openArchive lists the entries when all of them together stay within the limits.
func openArchive(archive []byte) ([]*zip.File, string, *Error) {
	if len(archive) > MaxSetBytes {
		return nil, "", &Error{Text: fmt.Sprintf("the archive is larger than %d MB", MaxSetBytes>>20)}
	}
	// Each entry has this header, so the count is never too small. It comes first,
	// because the library makes a record for each entry, and a small archive can have
	// hundreds of thousands.
	if bytes.Count(archive, entryHeader) > maxSetEntries {
		return nil, "", &Error{Text: fmt.Sprintf("the archive has more than %d entries", maxSetEntries)}
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, "", &Error{Text: "the file is not a whole .zip archive"}
	}
	left, names := uint64(maxUnpackedBytes), map[string]bool{}
	for _, entry := range reader.File {
		if problem := checkEntry(entry); problem != nil {
			return nil, "", problem
		}
		if names[entry.Name] {
			return nil, "", &Error{Text: "the archive has the same entry twice" + namedEntry(entry.Name)}
		}
		names[entry.Name] = true
		if entry.UncompressedSize64 > left {
			return nil, "", &Error{Text: fmt.Sprintf("the archive is larger than %d MB when it is unpacked", maxUnpackedBytes>>20)}
		}
		left -= entry.UncompressedSize64
	}
	return reader.File, reader.Comment, nil
}

// checkEntry refuses a path that leaves the archive, and everything that is no file or
// directory. Bloom does not write these files, but an archive with one of them is not
// what it says it is.
func checkEntry(entry *zip.File) *Error {
	name := strings.TrimSuffix(entry.Name, "/")
	const encrypted = 1
	switch {
	case !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00"):
		return &Error{Text: "the archive has an entry with a path that is not allowed" + namedEntry(entry.Name)}
	case strings.Count(name, "/") >= maxLevels:
		return &Error{Text: fmt.Sprintf("the archive has more than %d levels of directories", maxLevels)}
	case !entry.Mode().IsRegular() && !entry.Mode().IsDir():
		return &Error{Text: "the archive has an entry that is not a file" + namedEntry(entry.Name)}
	case entry.Flags&encrypted != 0:
		return &Error{Text: "the archive has a password"}
	}
	return nil
}

// unpack reads one entry. The size in the archive can be a lie, so it counts itself, and
// returns at most one byte more than allowed.
func unpack(entry *zip.File, most int64) ([]byte, error) {
	damaged := &Error{Text: "an entry of the archive is damaged" + namedEntry(entry.Name)}
	content, err := entry.Open()
	if err != nil {
		return nil, damaged
	}
	data, err := io.ReadAll(io.LimitReader(content, most+1))
	if err = errors.Join(err, content.Close()); err != nil {
		return nil, damaged
	}
	return data, nil
}

// readFiles reads each definition once and keeps its text and not its typed values.
func readFiles(ctx context.Context, entries []*zip.File) ([]SetFile, error) {
	found := map[string]SetFile{}
	candidates, unknownFormat := definitionEntries(entries)
	good := 0
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		content, err := unpack(candidate.entry, maxFileBytes)
		if err != nil {
			return nil, err
		}
		file := readFile(content, candidate)
		if file.Problem == nil {
			good++
		}
		earlier, twice := found[file.ID]
		if twice && earlier.Problem == nil && file.Problem == nil && earlier.Format == file.Format {
			return nil, &Error{Text: "the archive has two definitions of the site" + named(file.ID)}
		}
		if !twice || better(file, earlier) {
			found[file.ID] = file
		}
	}
	if good == 0 {
		return nil, noDefinitions(len(candidates), unknownFormat)
	}
	files := make([]SetFile, 0, len(found))
	for _, file := range found {
		files = append(files, file)
	}
	slices.SortFunc(files, func(a, b SetFile) int { return cmp.Compare(a.ID, b.ID) })
	return files, nil
}

func noDefinitions(candidates int, unknownFormat bool) *Error {
	switch {
	case candidates > 0:
		return &Error{Text: "Bloom cannot read any definition in the archive"}
	case unknownFormat:
		return &Error{Text: fmt.Sprintf("the archive only has definitions in other formats than %d and %d", oldestFormat, newestFormat)}
	default:
		return &Error{Text: "the archive has no definitions"}
	}
}

// better prefers a file that Bloom can read, and then the newer format.
func better(file, earlier SetFile) bool {
	if (file.Problem == nil) != (earlier.Problem == nil) {
		return file.Problem == nil
	}
	return file.Format > earlier.Format
}

type definitionEntry struct {
	entry  *zip.File
	name   string
	format int
}

// definitionEntries finds the definitions. An archive without a directory for each
// format is one that an operator made, and every YAML file in it counts.
func definitionEntries(entries []*zip.File) (found []definitionEntry, unknownFormat bool) {
	var plain []definitionEntry
	for _, entry := range entries {
		if entry.Mode().IsDir() {
			continue
		}
		if parts := formatPath.FindStringSubmatch(entry.Name); parts != nil {
			format, err := strconv.Atoi(parts[1])
			if err != nil || format < oldestFormat || format > newestFormat {
				unknownFormat = true
				continue
			}
			found = append(found, definitionEntry{entry: entry, name: parts[2], format: format})
			continue
		}
		if parts := plainPath.FindStringSubmatch(entry.Name); parts != nil && !strings.Contains("/"+entry.Name, "/.") {
			plain = append(plain, definitionEntry{entry: entry, name: parts[1], format: oldestFormat})
		}
	}
	if len(found) == 0 && !unknownFormat {
		return plain, false
	}
	return found, unknownFormat
}

func readFile(content []byte, candidate definitionEntry) SetFile {
	file := SetFile{ID: candidate.name, Format: candidate.format, Content: content}
	definition, err := Read(content)
	if problem, ok := errors.AsType[*Error](err); ok {
		// Nobody can use the text, and one byte too many is all that is known of a
		// file that is too large.
		file.Problem, file.Content = problem, nil
		return file
	}
	file.ID, file.Name, file.Type = definition.ID, definition.Name, definition.Type
	return file
}

// readablePath is a path that a message may repeat.
var readablePath = regexp.MustCompile(`^[\p{L}\d_./ -]{1,120}$`)

func namedEntry(name string) string {
	if !readablePath.MatchString(name) {
		return ""
	}
	return ": " + name
}

func firstLine(text []byte) string {
	for line := range strings.Lines(strings.ToValidUTF8(string(text), "")) {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			letters := []rune(line)
			return string(letters[:min(len(letters), maxLicenseLetters)])
		}
	}
	return ""
}

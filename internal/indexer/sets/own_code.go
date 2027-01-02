package sets

import "strings"

// ownCode are the sites that other apps reach with code of their own instead of a
// definition (section 3 of docs/research/indexers-and-download-clients.md), and the three
// kinds of a general feed. Spec 0007 wants them in the list, because an operator looks for
// them there.
const ownCode = `AlphaRatio, Anidex, Anidub, Anilibria, AnimeBytes, AnimeZ, AudioBookBay, AvistaZ, BakaBT, BeyondHD, BigBbs, BitHDTV,
BrasilTracker, BroadcastheNet, BrokenStones, CinemaZ, Crumbs, DesiGaane, DICMusic, DivxTotal, DonTorrent, EpubLibre, EraiRaws,
ExoticaZ, Fanzub, FileList, GazelleGames, GreatPosterWall, HDBits, HDRTorrent, Headphones, ImmortalSeed, IPTorrents, Knaben, Libble,
LostFilm, Magnetico, MejorTorrent, MTeamTp, MyAnonamouse, Nebulance, NorBits, NzbIndex, Orpheus, PassThePopcorn, PixelHD, PreToMe,
PrivateHD, Redacted, RevolutionTT, RevoPeers, RSS feed, RuTracker, SceneHD, Shazbat, Simurg, SpeedCD, SubsPlease, TamilMV, Toloka,
TorrentBytes, TorrentDay, TorrentPotato, TorrentsCSV, TorrentSyndikat, TVStore, Uniotaku, XSpeeds`

const ownCodeProblem = "Bloom does not support this site yet"

// ownCodeSites returns them without those that the set in use has too.
func ownCodeSites(inSet map[string]bool) []AvailableSite {
	var sites []AvailableSite
	for name := range strings.SplitSeq(ownCode, ",") {
		name = strings.TrimSpace(name)
		id := strings.ReplaceAll(strings.ToLower(name), " ", "-")
		if !inSet[id] {
			sites = append(sites, AvailableSite{ID: id, Name: name, Problem: ownCodeProblem})
		}
	}
	return sites
}

import { workKinds, type WorkKind } from './workKind';

export type Progress = {
	current_page: number;
	last_read: string;
	completed: boolean;
};

export type Archive = {
	id: string;
	title: string;
	summary: string | null;
	language: string | null;
	category: string | null;
	release_date: string | null;
	page_count: number;
	file_path: string;
	// True when the archive format supports writing metadata into the archive
	// file (false for PDFs). Present only on the single-archive detail response.
	metadata_writable?: boolean;
	created_at: string;
	updated_at: string;

	// The backend builds these by appending onto a zero-value Go slice, so an
	// archive with zero of a given relation serializes it as JSON `null`, not
	// `[]` - genuinely nullable, not just optional. Every consumer needs to
	// account for that (see EditArchiveSheet's `?? []` when seeding editable
	// state - the bug that happens when you don't).
	artists: string[] | null;
	tags: string[] | null;
	parodies: string[] | null;
	circles: string[] | null;
	characters: string[] | null;

	// Populated on the single-archive detail response only (GET
	// /api/archives/{id} and the metadata preview endpoints). List/search
	// responses leave it `null` to save a query per row. `source` is derived
	// backend-side from each URL's host, not stored.
	urls: ArchiveSourceLink[] | null;

	progress: Progress | null;
	thumbs_ready: boolean;
	is_favorited: boolean;
	rating: number | null;

	// The 0-based page currently used as this archive's cover (see
	// coverSrc() below) - defaults to 0, changeable via
	// PUT /api/archives/{id}/cover.
	cover_page: number;
};

export type ArchiveSourceLink = { source: string; url: string };

export type Imageset = {
	id: string;
	library_id: string;
	title: string;
	summary: string | null;
	language: string | null;
	category: string | null;
	release_date: string | null;
	page_count: number;
	created_at: string;
	updated_at: string;
	artists: string[] | null;
	tags: string[] | null;
	parodies: string[] | null;
	circles: string[] | null;
	characters: string[] | null;
	urls: ArchiveSourceLink[] | null;
	progress: Progress | null;
	thumbs_ready: boolean;
	is_favorited: boolean;
	rating: number | null;
	cover_page: number;
};

export type ImagesetListResponse = {
	items: Imageset[];
	total: number;
	page: number;
	limit: number;
};

export type ImagesetFacetsResponse = {
	artists: string[];
	tags: string[];
};

export function imagesetCoverSrc(imageset: { id: string; cover_page: number }): string {
	return workKinds.imageset.coverSrc(imageset);
}

export function imagesetPageUrl(imagesetId: string, index: number): string {
	return workKinds.imageset.pageSrc(imagesetId, index);
}

// Builds the URL for an archive's cover image, versioned with cover_page so
// the browser's long-lived immutable cache (see GetCover on the backend)
// busts itself the moment the chosen page changes, without giving up
// caching the rest of the time.
export function coverSrc(archive: { id: string; cover_page: number }): string {
	return workKinds.archive.coverSrc(archive);
}

// Archive.urls (ArchiveSourceLink[]) and FetchedMetadata.urls (string[]) are
// two different wire shapes for the same concept - the detail response
// enriches each link with its derived source, the fetch/apply endpoints
// don't. Go through this instead of an ad-hoc `.map((u) => u.url)` at each
// call site so there's one place to update if that ever changes.
export function sourceLinkUrls(links: ArchiveSourceLink[] | null | undefined): string[] {
	return links?.map((l) => l.url) ?? [];
}

export type ArchiveListResponse = {
	items: Archive[];
	total: number;
	page: number;
	limit: number;
};

export type ReadingListArchivePreview = {
	id: string;
	cover_page: number;
};

export type ReadingList = {
	id: string;
	name: string;
	archive_count: number;
	imageset_count: number;
	created_at: string;
	updated_at: string;
	/** Up to four most recently added accessible covers, present on list listings. */
	previews?: ReadingListArchivePreview[];
};

export type ReadingListCollection = { items: ReadingList[] };

export type ArchiveReadingList = ReadingList & { contains: boolean };

export type ArchiveReadingListCollection = { items: ArchiveReadingList[] };

export type SortOption = 'latest' | 'title' | 'release';

// The shape returned by POST /api/archives/{id}/metadata and
// POST /api/archives/{id}/metadata/{source} - these only ever run the
// pipeline/source and hand back a *preview* of what it found. Nothing is
// persisted until the archive's own PATCH endpoint is called (i.e. the
// normal Save button), so a field being null here just means "this
// source/pipeline didn't provide a value for it", not "clear it".
// page_count is intentionally omitted - it isn't editable (see
// UpdateArchiveRequest's comment on the backend), so there's nothing to
// diff/apply it against.
export type FetchedMetadata = {
	title: string | null;
	summary: string | null;
	language: string | null;
	category: string | null;
	release_date: string | null;
	artists: string[] | null;
	tags: string[] | null;
	parodies: string[] | null;
	circles: string[] | null;
	characters: string[] | null;
	urls: string[] | null;
};

// GET /api/metadata/sources?library_id=X - the enabled state is per-library
// (each library has its own library_source rows), so this always needs a
// library_id, unlike the archive-scoped fetch endpoints above.
export type MetadataSourceInfo = {
	name: string;
	priority: number;
	enabled: boolean;
};

// GET /api/archives/{id}/metadata/{source}/search - a lightweight preview
// card for manual selection, NOT the full metadata.Result. The backend only
// populates the rest of a result's fields (summary/category/release_date/
// artists/parodies/circles/characters) when it actually applies a pick via
// POST .../metadata/{source}/{source_id} - which persists immediately, with
// no preview mode. MetadataFetchDialog deliberately never calls that
// endpoint, so a diff built from a picked search result can only ever cover
// what's here: title/language/tags.
export type MetadataSearchResult = {
	id: string;
	title: string;
	cover_url: string;
	language: string;
	tags: string[] | null;
	page_count: number;
	updated_at: string | null;
};

// Both endpoints reflect only what's actually in use across libraries right
// now (nothing is seeded ahead of time) - see GetCategories/GetLanguages.
export type ArchiveLanguage = {
	code: string;
	name: string;
};

export type Tag = {
	id: number;
	name: string;
	description: string | null;
	count: number;
};

export type TagListResponse = {
	items: Tag[];
	total: number;
	page: number;
	limit: number;
};

export type Character = {
	id: number;
	name: string;
	count: number;
};

export type CharacterListResponse = {
	items: Character[];
	total: number;
	page: number;
	limit: number;
};

export type Parody = {
	id: number;
	name: string;
	count: number;
};

export type ParodyListResponse = {
	items: Parody[];
	total: number;
	page: number;
	limit: number;
};

export type Circle = {
	id: number;
	name: string;
	count: number;
};

export type CircleListResponse = {
	items: Circle[];
	total: number;
	page: number;
	limit: number;
};

export type CircleArtist = {
	id: number;
	name: string;
};

export type ArtistCover = {
	archive_id: string;
	page: number;
	thumbs_ready: boolean;
};

// GET /api/artists/all returns names only (its consumers are pickers).
export type Artist = {
	id: number;
	name: string;
	count: number;
};

// GET /api/artists items.
export type ArtistListItem = Artist & {
	cover?: ArtistCover;
	is_favorited: boolean;
	rating: number | null;
};

// GET /api/artists/{id}.
export type ArtistDetail = ArtistListItem & {
	aliases?: string[];
	urls?: string[];
	circles?: CircleArtist[];
};

export type ArtistListResponse = {
	items: ArtistListItem[];
	total: number;
	page: number;
	limit: number;
};

// GET /api/audio/{id} - one audio work with its ordered tracks and images.
// The list endpoint omits the five array fields (see AudioListItem).
export type AudioTrack = {
	index: number;
	name: string;
	/** Folder path under the work ("/"-separated, any depth); "" for the root. */
	folder: string;
	duration_seconds: number;
};

export type AudioImage = {
	index: number;
	name: string;
};

// POST /api/audio/{id}/metadata/dlsite/{product_id}: the fields a manual
// DLsite search prefills into the Edit audio sheet. Nothing is saved until the
// sheet's Save submits cover_url with the rest of the form.
export type AudioMetadataPreview = {
	product_id: string;
	title: string;
	release_date: string | null;
	circle: string | null;
	tags: string[];
	voice_actors: string[];
	cover_url: string | null;
	store_url: string | null;
};

export type Audio = {
	id: string;
	title: string;
	library_id: string;
	duration_seconds: number;
	release_date: string | null;
	language: string | null;
	circle: string | null;
	/** RJ/VJ/BJ product code, or "" when the folder and title have none. */
	dlsite_id: string;
	/** DLsite product page, or "" when it is not known. */
	dlsite_url: string;
	artists: string[];
	tags: string[];
	voice_actors: string[];
	tracks: AudioTrack[];
	images: AudioImage[];
	cover_ready: boolean;
	/** Cached cover render time; changes when the cover is re-rendered. */
	cover_updated_at: string | null;
	/** Rendered cover size, for reserving its space before it loads. */
	cover_width: number;
	cover_height: number;
	/** 0-based gallery image the cover is rendered from; defaults to 0. */
	cover_index: number;
	is_favorited: boolean;
	is_played: boolean;
	is_completed: boolean;
	rating: number | null;
	updated_at: string;
};

// GET /api/audio list rows: the same scalars minus detail-only fields
// (cover_index, dlsite_id, dlsite_url) and the per-work arrays. The list's
// cover URL is versioned by mtime.
export type AudioListItem = Omit<
	Audio,
	| 'artists'
	| 'tags'
	| 'voice_actors'
	| 'tracks'
	| 'images'
	| 'cover_index'
	| 'dlsite_id'
	| 'dlsite_url'
>;

export type AudioListResponse = {
	items: AudioListItem[];
	total: number;
	page: number;
	limit: number;
};

export type VoiceActor = {
	id: number;
	name: string;
	count: number;
};

export type VoiceActorListResponse = {
	items: VoiceActor[];
	total: number;
	page: number;
	limit: number;
};

// Cover URL carries the cached render's mtime so the long-lived immutable
// cache busts when the cover is re-rendered (quality change, different chosen
// gallery image). Falls back to updated_at until a cover exists.
export function audioCoverSrc(audio: {
	id: string;
	updated_at: string;
	cover_updated_at?: string | null;
}): string {
	return `/api/audio/${audio.id}/cover?v=${encodeURIComponent(audio.cover_updated_at ?? audio.updated_at)}`;
}

// GET /api/search - one name match from a metadata entity category
// (artists, tags, parodies, circles, characters). Unlike the archive
// category, these are global entities (not scoped to a library).
export type SearchEntityResult = {
	id: number;
	name: string;
	count: number;
};

export type SearchEntityResponse = {
	items: SearchEntityResult[];
	total: number;
};

export type SearchArchiveResponse = {
	items: Archive[];
	total: number;
};

// GET /api/search - the voice-work category, same item shape as GET /api/audio.
export type SearchAudioResponse = {
	items: AudioListItem[];
	total: number;
};

export type SearchImagesetResponse = {
	items: Imageset[];
	total: number;
};
// GET /api/search - results grouped by category, each independently capped
// (via the `limit` param) and separately counted via its own `total`.
export type SearchResponse = {
	archives: SearchArchiveResponse;
	imagesets: SearchImagesetResponse;
	audio: SearchAudioResponse;
	artists: SearchEntityResponse;
	circles: SearchEntityResponse;
	tags: SearchEntityResponse;
	parodies: SearchEntityResponse;
	characters: SearchEntityResponse;
};

export type Library = {
	id: string;
	name: string;
	path: string;
	type: string;
	/** Periodic rescan cadence in minutes. 0 means periodic scanning is off. */
	scan_interval_minutes: number;
	/** Whether the backend's filesystem watcher is running for this library. */
	watch_enabled: boolean;
	/**
	 * Audio only: folder path each work opens on. Empty = first folder whose name
	 * contains SEあり with tracks, else the first folder with tracks.
	 */
	default_audio_folder: string;
	/** Absent when the library has never been scanned. */
	last_scanned_at?: string;
	created_at: string;
	updated_at: string;
};

// Archive-only screens (home carousels, archive back links, global search)
// need a doujinshi library; imageset and audio libraries have their own views.
export function firstArchiveLibrary(libraries: Library[]): Library | undefined {
	return libraries.find((library) => library.type === 'doujinshi');
}

export function libraryTypeLabel(type: string): string {
	switch (type) {
		case 'imageset':
			return 'Image set';
		case 'doujinshi':
			return 'Doujinshi';
		case 'audio':
			return 'Audio';
		default:
			return type.charAt(0).toUpperCase() + type.slice(1);
	}
}

export type LibrarySource = {
	source: string;
	enabled: boolean;
	cookies?: string;
	api_key?: string;
	magazine_blocklist: string[];
	misc_blocklist: string[];
	/** DLsite UI locale; absent/empty falls back to English. */
	locale?: string;
	/** Stored remote-source order; null/absent when never reordered. */
	priority?: number | null;
};

export type LibraryType = {
	type: string;
	supported: boolean;
};

export type LibraryBrowseEntry = {
	name: string;
	path: string;
};

export type LibraryBrowseResponse = {
	path: string;
	/** Absent at the filesystem root. */
	parent?: string;
	entries: LibraryBrowseEntry[];
};

export type SortOptionResponse = {
	value: string;
	display_name: string;
};

// GET/PATCH /api/reader-settings - per-user reader preferences, stored
// backend-side (not localStorage) so they sync across devices/browsers, same
// as reading progress. GET always returns a full, usable object even if the
// user has never customized anything (the backend has its own defaults and
// only creates a row on the first PATCH) - there's no "unset" state to
// handle on this side.
//
// view_mode and reading_direction are orthogonal: view_mode picks paged vs.
// scroll, reading_direction only decides which physical side is
// "next" while paged (irrelevant in scroll mode, which always scrolls
// top-to-bottom). The slideshow fields are used by the favorite-pages viewer
// but stored here so they sync across devices like every other reader
// preference.
export type ViewMode = 'paged' | 'scroll';
export type ReadingDirection = 'ltr' | 'rtl';
export type PageLayout = 'single' | 'double';
export type FitMode = 'width' | 'height' | 'original';
export type ReaderBackground = 'black' | 'white' | 'gray';

export type ReaderSettings = {
	view_mode: ViewMode;
	reading_direction: ReadingDirection;
	page_layout: PageLayout;
	fit_mode: FitMode;
	background: ReaderBackground;
	slideshow_interval_seconds: number;
	slideshow_loop: boolean;
};

// One favorited image in GET /api/favorites/pages: an archive page or an
// audio gallery image. page_index is that work's 0-based page/image index.
type FavoriteImageBase = {
	title: string;
	page_count: number;
	page_index: number;
	favorited_at: string;
	// Source work timestamp; audio previews version their URL with it.
	updated_at: string;
};

export type FavoriteImageItem =
	| (FavoriteImageBase & { kind: 'archive'; archive_id: string; audio_id?: undefined })
	| (FavoriteImageBase & {
			kind: 'imageset';
			imageset_id: string;
			archive_id?: undefined;
			audio_id?: undefined;
	  })
	| (FavoriteImageBase & { kind: 'audio'; audio_id: string; archive_id?: undefined });

export type FavoriteImageListResponse = {
	items: FavoriteImageItem[];
	total: number;
	page: number;
	limit: number;
};

type PageFavoriteImage = Exclude<FavoriteImageItem, { kind: 'audio' }>;

function pageFavoriteWork(item: PageFavoriteImage): { config: WorkKind; id: string } {
	return item.kind === 'archive'
		? { config: workKinds.archive, id: item.archive_id }
		: { config: workKinds.imageset, id: item.imageset_id };
}

// Stable identity across the mixed feed; archive and audio ids can collide.
export function favoriteImageKey(item: FavoriteImageItem): string {
	if (item.kind === 'audio') return `audio:${item.audio_id}:${item.page_index}`;

	const { config, id } = pageFavoriteWork(item);

	return config.favoriteKey(id, item.page_index);
}

// The full image used by the feed grid and viewer. Audio uses the cached
// preview render because gallery originals can be much larger than a page; a
// rescan can reuse an index for a different file, so version it like the
// gallery does.
export function favoriteImageSrc(item: FavoriteImageItem): string {
	if (item.kind === 'audio') {
		return `/api/audio/${item.audio_id}/images/${item.page_index}/preview?v=${encodeURIComponent(item.updated_at)}`;
	}

	const { config, id } = pageFavoriteWork(item);

	return config.pageSrc(id, item.page_index);
}

// "p. 3" for archive pages, "img. 3" for audio images (both 1-based).
export function favoriteImageLabel(item: FavoriteImageItem): string {
	return item.kind === 'audio' ? `img. ${item.page_index + 1}` : `p. ${item.page_index + 1}`;
}

// Where the item lives in the library.
export function favoriteImageWorkHref(
	item: FavoriteImageItem
): `/a/${string}` | `/audio/${string}` | `/imageset/${string}` {
	if (item.kind === 'audio') return `/audio/${item.audio_id}`;

	const { config, id } = pageFavoriteWork(item);

	return config.detailHref(id);
}

export function favoriteImageOpenLabel(item: FavoriteImageItem): string {
	if (item.kind === 'audio') return 'Open work';

	return pageFavoriteWork(item).config.openLabel;
}

// The per-item favorite endpoint used to remove it from either feed.
export function favoriteImageEndpoint(item: FavoriteImageItem): string {
	if (item.kind === 'audio') {
		return `/api/audio/${item.audio_id}/images/${item.page_index}/favorite`;
	}

	const { config, id } = pageFavoriteWork(item);

	return config.pageFavoriteEndpoint(id, item.page_index);
}

// Archive page originals keep their source extension; audio serves WebP.
export function favoriteImageDownloadName(item: FavoriteImageItem): string {
	if (item.kind === 'audio') return `${item.audio_id}-image-${item.page_index + 1}.webp`;

	const { config, id } = pageFavoriteWork(item);

	return config.downloadName(id, item.page_index);
}

// One archive within a DuplicateGroup, as returned by GET /api/admin/duplicates.
export type DuplicateArchive = {
	id: string;
	title: string;
	library_id: string;
	cover_page: number;
	// Mean per-point Hamming distance to the group's first member (which is
	// itself 0, i.e. the reference) - lower means more visually similar.
	distance: number;
	// Per-sample-point breakdown: p0 is the cover, p25/p50/p75 are that
	// fraction through the archive. Points either side hasn't hashed are
	// omitted rather than reported as 0.
	distances: Record<string, number>;
};

export type DuplicateGroup = {
	archives: DuplicateArchive[];
};

export type JobStatus = 'pending' | 'running' | 'done' | 'failed';

// One job row in the admin job monitor, from GET /api/admin/jobs.
export type JobView = {
	id: number;
	type: string;
	status: JobStatus;
	// Human-readable description of what the job acts on, derived from its
	// payload server-side (e.g. "archive:a3f9…", "library:main"). Empty when
	// the payload carries no recognisable target.
	target: string;
	attempts: number;
	max_attempts: number;
	error?: string;
	created_at: string;
	updated_at: string;
};

export type JobSnapshot = {
	// Always contains all four statuses, zero-filled - these are whole-queue
	// totals, not the length of the capped lists below.
	counts: Record<JobStatus, number>;
	// Pending + running jobs, running first. Capped server-side.
	active: JobView[];
	recent_failures: JobView[];
};

// One scheduled housekeeping task, from GET /api/admin/maintenance.
export type MaintenanceTask = {
	task: 'cover' | 'phash';
	/** Minutes between automatic runs. Fixed backend-side at 12 hours. */
	interval_minutes: number;
	/** Absent when the task has never run. */
	last_run_at?: string;
};

export type BackupInfo = { filename: string; size_bytes: number; created_at: string };

export type BackupSettings = {
	enabled: boolean;
	schedule_hour: number;
	interval_days: number;
	retention_count: number;
	last_run_at: string | null;
	next_run_at: string | null;
};

export type PendingRestore = { filename: string; staged_at: string };

export type BackupListResponse = {
	settings: BackupSettings;
	backups: BackupInfo[];
	pending_restore: PendingRestore | null;
	directory: string;
};

// Per-user API keys from GET/POST/DELETE /api/api-keys. Only the creation
// response carries the plaintext token, once; list responses are metadata-only.
export type ApiKeyScope = 'read' | 'write';

export type ApiKey = {
	id: string;
	name: string;
	prefix: string;
	scopes: ApiKeyScope[];
	expires_at: string | null;
	created_at: string;
};

export type ApiKeyListResponse = { keys: ApiKey[] };

export type CreatedApiKey = ApiKey & { key: string };

export type PasskeySummary = {
	id: string;
	name: string | null;
	created_at: string | null;
};

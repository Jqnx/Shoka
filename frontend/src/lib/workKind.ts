export type PageWorkKind = 'archive' | 'imageset';

export type WorkCover = {
	id: string;
	cover_page: number;
};

export type WorkKind = {
	apiBase: '/api/archives' | '/api/imagesets';
	detailPath: '/a' | '/imageset';
	relationSegment: 'archives' | 'imagesets';
	itemWord: string;
	itemsWord: string;
	openLabel: string;
	countKey: 'archive_count' | 'imageset_count';
	coverSrc(work: WorkCover): string;
	pageSrc(id: string, index: number): string;
	pageThumbnailSrc(id: string, index: number): string;
	pageFavoriteEndpoint(id: string, index: number): string;
	detailHref(id: string): `/a/${string}` | `/imageset/${string}`;
	favoriteKey(id: string, index: number): string;
	downloadName(id: string, index: number): string;
};

const archiveWorkKind = {
	apiBase: '/api/archives',
	detailPath: '/a',
	relationSegment: 'archives',
	itemWord: 'archive',
	itemsWord: 'archives',
	openLabel: 'Open in archive',
	countKey: 'archive_count',
	coverSrc: (work) => `/api/archives/${work.id}/cover?v=${work.cover_page}`,
	pageSrc: (id, index) => `/api/archives/${id}/pages/${index}`,
	pageThumbnailSrc: (id, index) => `/api/archives/${id}/pages/${index}/thumbnail`,
	pageFavoriteEndpoint: (id, index) => `/api/archives/${id}/pages/${index}/favorite`,
	detailHref: (id) => `/a/${id}`,
	favoriteKey: (id, index) => `archive:${id}:${index}`,
	downloadName: (id, index) => `${id}-page-${index + 1}`
} as const satisfies WorkKind;

const imagesetWorkKind = {
	apiBase: '/api/imagesets',
	detailPath: '/imageset',
	relationSegment: 'imagesets',
	itemWord: 'image set',
	itemsWord: 'image sets',
	openLabel: 'Open image set',
	countKey: 'imageset_count',
	coverSrc: (work) => `/api/imagesets/${work.id}/cover?v=${work.cover_page}`,
	pageSrc: (id, index) => `/api/imagesets/${id}/pages/${index}`,
	pageThumbnailSrc: (id, index) => `/api/imagesets/${id}/pages/${index}/thumbnail`,
	pageFavoriteEndpoint: (id, index) => `/api/imagesets/${id}/pages/${index}/favorite`,
	detailHref: (id) => `/imageset/${id}`,
	favoriteKey: (id, index) => `imageset:${id}:${index}`,
	downloadName: (id, index) => `${id}-page-${index + 1}.webp`
} as const satisfies WorkKind;

export const workKinds: Record<PageWorkKind, WorkKind> = {
	archive: archiveWorkKind,
	imageset: imagesetWorkKind
};

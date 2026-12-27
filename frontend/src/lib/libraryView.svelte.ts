import { browser } from '$app/environment';

export type LibraryView = 'grid' | 'list';

const STORAGE_KEY = 'shoka_library_view';

class LibraryViewController {
	#view = $state<LibraryView>('grid');

	get view(): LibraryView {
		return this.#view;
	}

	/** Restore the saved preference once on the client; invalid values keep the grid default. */
	init() {
		if (!browser) return;
		try {
			const stored = localStorage.getItem(STORAGE_KEY);
			this.#view = stored === 'grid' || stored === 'list' ? stored : 'grid';
		} catch {
			// Storage can be unavailable; keep the grid default.
		}
	}

	set(view: LibraryView) {
		this.#view = view;
		try {
			localStorage.setItem(STORAGE_KEY, view);
		} catch {
			// Storage failure must not undo the in-memory selection.
		}
	}
}

export const libraryView = new LibraryViewController();

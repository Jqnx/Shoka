import { afterNavigate, goto, replaceState } from '$app/navigation';
import { resolve } from '$app/paths';
import { page } from '$app/state';

type PageTab = NonNullable<App.PageState['tab']>;

type UrlTabsOptions<T extends PageTab> = {
	path: '/search' | '/favorites';
	tabs: readonly T[];
	defaultTab: T;
	pageParams: Record<string, T>;
};

export function createUrlTabs<T extends PageTab>(options: UrlTabsOptions<T>) {
	const { tabs, defaultTab, pageParams } = options;

	function isTab(value: unknown): value is T {
		return typeof value === 'string' && (tabs as readonly string[]).includes(value);
	}

	function tabFromUrl(): T {
		const value = page.url.searchParams.get('tab');

		return isTab(value) ? value : defaultTab;
	}

	// replaceState updates page.state, not page.url, so a tab clicked in this
	// session must be read back from state first.
	function currentTab(): T {
		const stored = page.state?.tab;

		return isTab(stored) ? stored : tabFromUrl();
	}

	// The tab lives in the URL so reloads, bookmarks, and returning from a
	// work keep the address bar naming what is visible.
	let tab = $state<T>(currentTab());

	// afterNavigate fires for real navigations (including Back/Forward) but not
	// for the replaceState used by tab clicks.
	afterNavigate((nav) => {
		if (nav.type === 'goto') window.scrollTo({ top: 0, behavior: 'smooth' });
		tab = currentTab();
	});

	function setTab(next: string) {
		tab = isTab(next) ? next : defaultTab;

		const params = new URLSearchParams(page.url.searchParams);
		if (tab === defaultTab) params.delete('tab');
		else params.set('tab', tab);

		const query = params.toString();
		replaceState(resolve(`${options.path}?${query}`), { tab });
	}

	// Lists sharing the page URL paginate independently, so each tab carries
	// its own page parameter and remembers itself.
	function goToPage(param: string, value: number) {
		const params = new URLSearchParams(page.url.searchParams);
		params.set(param, String(value));

		const targetTab = pageParams[param];
		if (targetTab) params.set('tab', targetTab);

		goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
	}

	return {
		get tab() {
			return tab;
		},
		setTab,
		goToPage
	};
}

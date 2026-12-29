import { goto } from '$app/navigation';
import { resolve } from '$app/paths';
import { page } from '$app/state';

export const ANY_FILTER = 'any';
export const DEFAULT_SORT = 'created_at_desc';
export const RATING_VALUES = ['any', '1', '2', '3', '4', '5'] as const;

export const READ_STATUS_OPTIONS = [
	{ value: ANY_FILTER, label: 'Any status' },
	{ value: 'unread', label: 'Unread' },
	{ value: 'in_progress', label: 'In progress' },
	{ value: 'completed', label: 'Completed' }
] as const;

export function ratingLabel(value: string): string {
	return value ? `${value} star${value === '1' ? '' : 's'}` : 'Any rating';
}

export function readStatusLabel(value: string): string {
	return (
		READ_STATUS_OPTIONS.find((option) => option.value === (value || ANY_FILTER))?.label ??
		'Any status'
	);
}

export function updateListParam(name: string, value: string | null) {
	const params = new URLSearchParams(page.url.searchParams);
	if (value === null || !value || (name !== 'q' && value === ANY_FILTER)) params.delete(name);
	else params.set(name, value);
	params.delete('page');
	goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true, keepFocus: true });
}

export function updateListMultiParam(name: string, values: string[]) {
	const params = new URLSearchParams(page.url.searchParams);
	params.delete(name);
	for (const value of values) {
		if (value) params.append(name, value);
	}
	params.delete('page');
	goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true, keepFocus: true });
}

export function clearListParams(keys: string[]) {
	const params = new URLSearchParams(page.url.searchParams);
	for (const key of keys) params.delete(key);
	goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
}

export function goToListPage(value: number) {
	const params = new URLSearchParams(page.url.searchParams);
	params.set('page', String(value));
	goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
}

export function currentShuffleHref(): string {
	const params = new URLSearchParams(page.url.searchParams);
	params.set('shuffle', '1');
	return resolve(`${page.url.pathname}?${params}`);
}

<script lang="ts">
	import { page } from '$app/state';
	import { enhance } from '$app/forms';
	import { cn } from '$lib/utils.js';
	import EditArchiveSheet from '$lib/components/EditArchiveSheet.svelte';
	import PageWorkDetail from '$lib/components/PageWorkDetail.svelte';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import { Download, Save } from '@lucide/svelte';
	import { can } from '$lib/auth/permissions';
	import { firstArchiveLibrary } from '$lib/types';
	import { safeReturnPath } from '$lib/navigation';

	let { data, form } = $props();
	const a = $derived(data.archive);

	const canEdit = $derived(can(page.data.user, { archive: ['update'] }));
	const canDelete = $derived(can(page.data.user, { archive: ['delete'] }));
	const canSetCover = $derived(can(page.data.user, { archive: ['cover'] }));
	const canWriteMetadata = $derived(can(page.data.user, { metadata: ['write'] }));
	const canGenerateThumbnails = $derived(can(page.data.user, { archive: ['thumbnail'] }));

	let savingMetadata = $state(false);

	// Archive.artists is just names (matching everywhere else metadata is
	// stored free-text) - resolve to the matching artist's id, if any, from
	// the already-loaded full list so the name can link to its detail page.
	// An artist not found there (e.g. a brand new one not yet reflected in
	// allArtists) just renders as plain text instead of a broken link.
	function artistId(name: string) {
		return data.allArtists.find((artist) => artist.name === name)?.id;
	}

	function artistHref(name: string) {
		const id = artistId(name);
		return id === undefined ? undefined : `/artist/${id}`;
	}

	// ArchiveCard links here with a `from` param carrying the exact list page
	// (library + sort/filters/pagination) the user came from, so "back" can
	// return there as left. The single-archive endpoint doesn't say which
	// library this archive belongs to, so without `from` we can't know which
	// one to link/label with either - fall back to the first library, same
	// as the rest of the app until that's exposed.
	const fromParam = $derived(safeReturnPath(page.url.searchParams.get('from')));
	// `from`'s first path segment is only a library id when the user came from
	// a library listing - coming from e.g. /admin/duplicates it's "admin",
	// which must not flow on as a real library id (it would make
	// MetadataFetchDialog fail open on every source). Validate it against the
	// libraries actually loaded before trusting it.
	const fromSegment = $derived(fromParam?.match(/^\/([^/?]+)/)?.[1]);
	const fromLibraryId = $derived.by(() => {
		const library = fromSegment
			? data.libraries.find((candidate) => candidate.id === fromSegment)
			: undefined;

		// Only doujinshi libraries are archive contexts; a stale/audio or
		// imageset `from` would mis-gate the metadata-source picker here.
		return library && library.type === 'doujinshi' ? library.id : undefined;
	});
	// Same resolved id used for both the back-link label and, further down,
	// which library's metadata source settings the edit sheet's fetch dialog
	// should respect (see MetadataFetchDialog's disabled-source picker).
	const libraryId = $derived(fromLibraryId ?? firstArchiveLibrary(data.libraries)?.id ?? '');

	const archivesHref = $derived(
		fromParam ||
			(firstArchiveLibrary(data.libraries) ? `/${firstArchiveLibrary(data.libraries)!.id}` : '/')
	);
	const archivesLabel = $derived(
		data.libraries.find((l) => l.id === libraryId)?.name ?? 'Archives'
	);
	const formError = $derived(
		form &&
			'action' in form &&
			'error' in form &&
			typeof form.action === 'string' &&
			[
				'markRead',
				'markUnread',
				'toggleFavorite',
				'setRating',
				'clearRating',
				'saveMetadata',
				'resetCover',
				'deleteArchive'
			].includes(form.action)
			? form.error
			: null
	);
</script>

<PageWorkDetail
	kind="archive"
	work={a}
	backHref={archivesHref}
	backLabel={archivesLabel}
	{fromParam}
	{canDelete}
	{canSetCover}
	{canGenerateThumbnails}
	deleteAction="deleteArchive"
	deleteNoun="archive"
	deleteFileLabel="Also delete the file from disk"
	{formError}
	{artistHref}
	tagHref={(name) => `/tag/${encodeURIComponent(name)}`}
	circleHref={(name) => `/circle/${encodeURIComponent(name)}`}
	parodyHref={(name) => `/parody/${encodeURIComponent(name)}`}
	characterHref={(name) => `/character/${encodeURIComponent(name)}`}
>
	{#snippet headerExtras()}
		{#if canEdit}
			<EditArchiveSheet
				archive={a}
				{libraryId}
				categories={data.categories}
				languages={data.languages}
				allArtists={data.allArtists}
				allTags={data.allTags}
				allCharacters={data.allCharacters}
				allParodies={data.allParodies}
				allCircles={data.allCircles}
			/>
		{/if}
	{/snippet}

	{#snippet menuExtras()}
		{#if canWriteMetadata && a.metadata_writable === true}
			<form
				method="POST"
				action="?/saveMetadata"
				use:enhance={() => {
					savingMetadata = true;
					return async ({ update }) => {
						savingMetadata = false;
						await update();
					};
				}}
			>
				<DropdownMenu.Item disabled={savingMetadata}>
					{#snippet child({ props })}
						<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
							<Save />
							{savingMetadata ? 'Saving…' : 'Save metadata to archive'}
						</button>
					{/snippet}
				</DropdownMenu.Item>
			</form>
		{/if}
		<DropdownMenu.Item>
			{#snippet child({ props })}
				<!-- eslint-disable svelte/no-navigation-without-resolve -- /api/* is proxied to the Go backend, not an app route -->
				<a href="/api/archives/{a.id}/metadata/download" download="ComicInfo.xml" {...props}>
					<Download />
					Download metadata
				</a>
				<!-- eslint-enable svelte/no-navigation-without-resolve -->
			{/snippet}
		</DropdownMenu.Item>
	{/snippet}
</PageWorkDetail>

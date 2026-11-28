<script lang="ts">
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { ImageOff, Search, Sparkles } from '@lucide/svelte';
	import { errorMessage } from '$lib/api';
	import type { AudioMetadataPreview, MetadataSearchResult } from '$lib/types';

	let {
		audioId,
		title,
		canSearch,
		canApply,
		onPick,
		onApplied
	}: {
		audioId: string;
		title: string;
		canSearch: boolean;
		canApply: boolean;
		onPick: (preview: AudioMetadataPreview) => void;
		onApplied: () => void;
	} = $props();

	let open = $state(false);
	let searchQuery = $state('');
	let loading = $state(false);
	let picking = $state(false);
	let fetching = $state(false);
	let error = $state<string | null>(null);
	let fetchError = $state<string | null>(null);
	let results = $state<MetadataSearchResult[] | null>(null);

	function openSearch() {
		searchQuery = title;
		results = null;
		error = null;
		open = true;
	}

	async function runSearch() {
		if (loading) return;

		loading = true;
		error = null;
		results = null;

		const query = searchQuery.trim();
		const suffix = query ? `?q=${encodeURIComponent(query)}` : '';

		try {
			const res = await fetch(`/api/audio/${audioId}/metadata/dlsite/search${suffix}`);
			if (!res.ok) {
				error = await errorMessage(res, 'Failed to search DLsite.');
				return;
			}

			results = await res.json();
		} catch {
			error = 'Failed to search DLsite.';
		} finally {
			loading = false;
		}
	}

	async function pick(result: MetadataSearchResult) {
		picking = true;
		error = null;

		try {
			const res = await fetch(
				`/api/audio/${audioId}/metadata/dlsite/${encodeURIComponent(result.id)}`,
				{ method: 'POST' }
			);
			if (!res.ok) {
				error = await errorMessage(res, 'Failed to load this DLsite result.');
				return;
			}

			const preview: AudioMetadataPreview = await res.json();
			onPick(preview);
			open = false;
		} catch {
			error = 'Failed to load this DLsite result.';
		} finally {
			picking = false;
		}
	}

	async function fetchMetadata() {
		fetching = true;
		fetchError = null;

		try {
			const res = await fetch(`/api/audio/${audioId}/metadata/dlsite`, { method: 'POST' });
			if (!res.ok) {
				fetchError = await errorMessage(res, 'Failed to fetch DLsite metadata.');
				return;
			}

			onApplied();
		} catch {
			fetchError = 'Failed to fetch DLsite metadata.';
		} finally {
			fetching = false;
		}
	}
</script>

{#if canSearch || canApply}
	<div class="flex flex-col gap-2">
		<div class="flex gap-2">
			{#if canSearch}
				<Button type="button" variant="outline" class="flex-1 gap-1.5" onclick={openSearch}>
					<Search class="size-4" />
					Search metadata
				</Button>
			{/if}
			{#if canApply}
				<Button
					type="button"
					variant="outline"
					class="flex-1 gap-1.5"
					disabled={fetching}
					onclick={fetchMetadata}
				>
					<Sparkles class="size-4" />
					{fetching ? 'Fetching…' : 'Fetch metadata'}
				</Button>
			{/if}
		</div>
		{#if fetchError}
			<p class="text-sm text-destructive">{fetchError}</p>
		{/if}
	</div>
{/if}

<Dialog.Root
	bind:open
	onOpenChange={(isOpen) => {
		if (!isOpen) {
			results = null;
			error = null;
			fetchError = null;
		}
	}}
>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>Search DLsite</Dialog.Title>
			<Dialog.Description>
				Pick a product to prefill this work. Nothing is saved until you press Save.
			</Dialog.Description>
		</Dialog.Header>

		<form
			class="flex gap-2"
			onsubmit={(event) => {
				event.preventDefault();
				runSearch();
			}}
		>
			<Input
				bind:value={searchQuery}
				placeholder="Title or RJ/VJ/BJ product code"
				aria-label="DLsite search query"
			/>
			<Button type="submit" disabled={loading}>
				{loading ? 'Searching…' : 'Search'}
			</Button>
		</form>

		{#if error}
			<p class="text-sm text-destructive">{error}</p>
		{/if}

		{#if results !== null}
			{#if results.length === 0}
				<p class="text-sm text-muted-foreground">No results found.</p>
			{:else}
				<div class="flex max-h-[60vh] flex-col gap-2 overflow-y-auto">
					{#each results as result (result.id)}
						<button
							type="button"
							class="flex items-center gap-3 rounded-md border p-2 text-left transition-colors hover:bg-accent disabled:opacity-50"
							disabled={picking}
							onclick={() => pick(result)}
						>
							{#if result.cover_url}
								<img
									src={result.cover_url}
									alt=""
									class="h-16 w-12 shrink-0 rounded object-cover"
									loading="lazy"
								/>
							{:else}
								<div class="flex h-16 w-12 shrink-0 items-center justify-center rounded bg-muted">
									<ImageOff class="size-5 text-muted-foreground" />
								</div>
							{/if}
							<div class="min-w-0 flex-1">
								<p class="truncate text-sm font-medium">{result.title}</p>
								<p class="text-xs text-muted-foreground">{result.id}</p>
							</div>
						</button>
					{/each}
				</div>
			{/if}
		{/if}

		<Dialog.Footer showCloseButton />
	</Dialog.Content>
</Dialog.Root>

<script lang="ts">
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import { Button } from '$lib/components/ui/button/index.js';
	import { Checkbox } from '$lib/components/ui/checkbox/index.js';
	import { Input } from '$lib/components/ui/input/index.js';
	import { errorMessage } from '$lib/api';
	import { invalidateAll } from '$app/navigation';
	import { onDestroy, onMount, tick } from 'svelte';
	import { Plus } from '@lucide/svelte';
	import type {
		ArchiveReadingList,
		ArchiveReadingListCollection,
		ReadingList,
		ReadingListCollection
	} from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';

	type BulkResult = {
		requested: number;
		succeeded: number;
		failed: { id: string; error: string }[];
	};

	let {
		kind = 'archive',
		itemId,
		itemIds,
		onClose,
		onAdded,
		returnFocusTo
	}: {
		kind?: PageWorkKind;
		itemId?: string;
		itemIds?: string[];
		onClose: () => void;
		onAdded: () => void;
		returnFocusTo?: () => HTMLElement | null;
	} = $props();

	const singleMode = $derived(itemId !== undefined);
	const selectedCount = $derived(itemIds?.length ?? 0);
	const workKind = $derived(workKinds[kind]);
	const apiBase = $derived(workKind.apiBase);
	const itemWord = $derived(workKind.itemWord);
	const itemsWord = $derived(workKind.itemsWord);
	const itemPath = $derived(workKind.relationSegment);
	const countKey = $derived(workKind.countKey);

	let lists = $state<ArchiveReadingList[]>([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);
	let actionError = $state<string | null>(null);
	let pendingId = $state<string | null>(null);
	let creating = $state(false);
	let newListName = $state('');
	const mutating = $derived(pendingId !== null || creating);
	const busy = $derived(loading || mutating);
	let listRequest = 0;
	let active = true;
	let listRegion = $state<HTMLElement | null>(null);

	// A mutation can commit while the page's own revalidation fails. Treat that
	// revalidation failure as non-fatal so the committed list state is kept.
	async function revalidate() {
		try {
			await invalidateAll();
		} catch {
			// Keep the committed optimistic state; a later load will catch up.
		}
	}

	onDestroy(() => {
		active = false;
	});

	function captureFocus(): HTMLElement | null {
		const element = document.activeElement;
		return element instanceof HTMLElement && element !== document.body ? element : null;
	}

	function fallbackFocus(): HTMLElement | null {
		return (
			listRegion?.querySelector<HTMLElement>('[role="checkbox"], button') ??
			document.getElementById('new-reading-list-name')
		);
	}

	async function restoreFocus(target: HTMLElement | null) {
		await tick();
		if (!active || creating) return;

		const current = document.activeElement;
		const focusLost =
			current === null ||
			current === document.body ||
			(current instanceof HTMLElement &&
				(current.matches('[role="dialog"]') || current.matches('[role="alertdialog"]')));

		if (!focusLost) return;

		const next = target?.isConnected ? target : fallbackFocus();
		if (next?.isConnected) next.focus();
	}

	async function loadLists(quiet = false) {
		const request = ++listRequest;
		if (!quiet) {
			loading = true;
			loadError = null;
		}

		try {
			const url = singleMode
				? `${apiBase}/${encodeURIComponent(itemId ?? '')}/reading-lists`
				: '/api/reading-lists';
			const res = await fetch(url);
			if (request !== listRequest || !active) return;

			if (!res.ok) {
				if (!quiet) loadError = await errorMessage(res, 'Failed to load reading lists.');
				return;
			}

			if (singleMode) {
				const data = (await res.json()) as ArchiveReadingListCollection;
				if (request !== listRequest || !active) return;
				lists = data.items ?? [];
			} else {
				const data = (await res.json()) as ReadingListCollection;
				if (request !== listRequest || !active) return;
				lists = (data.items ?? []).map((list) => ({ ...list, contains: false }));
			}
			if (quiet) loadError = null;
		} catch {
			if (request === listRequest && active && !quiet) {
				loadError = 'Failed to load reading lists.';
			}
		} finally {
			if (request === listRequest && active && !quiet) loading = false;
		}
	}

	onMount(() => {
		void loadLists();
	});

	async function toggleList(list: ArchiveReadingList, member: boolean) {
		if (!singleMode || itemId === undefined || pendingId !== null) return;

		const focusTarget = captureFocus();
		actionError = null;
		const previousCount = list.archive_count;
		const previousImagesetCount = list.imageset_count;
		list[countKey] = Math.max(0, list[countKey] + (member ? 1 : -1));
		pendingId = list.id;

		try {
			const res = await fetch(
				`/api/reading-lists/${encodeURIComponent(list.id)}/${itemPath}/${encodeURIComponent(itemId)}`,
				{ method: member ? 'PUT' : 'DELETE' }
			);
			if (!active) return;

			if (!res.ok) {
				list.contains = !member;
				list.archive_count = previousCount;
				list.imageset_count = previousImagesetCount;
				actionError = await errorMessage(res, 'Failed to update reading list.');
				if (!active) return;
				if (res.status === 404) await loadLists(true);
				return;
			}

			await revalidate();
		} catch {
			if (active) {
				list.contains = !member;
				list.archive_count = previousCount;
				list.imageset_count = previousImagesetCount;
				actionError = 'Failed to update reading list.';
			}
		} finally {
			if (active) {
				pendingId = null;
				void restoreFocus(focusTarget);
			}
		}
	}

	async function addToBulkList(list: ArchiveReadingList, focusTarget = captureFocus()) {
		if (!active || singleMode || itemIds === undefined || pendingId !== null) return;

		actionError = null;
		pendingId = list.id;

		try {
			const res = await fetch(`/api/reading-lists/${encodeURIComponent(list.id)}/${itemPath}`, {
				method: 'POST',
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify({ ids: itemIds })
			});
			if (!active) return;

			if (!res.ok) {
				actionError = await errorMessage(res, `Failed to add ${itemsWord} to reading list.`);
				if (active && res.status === 404) await loadLists(true);
				return;
			}

			const result = (await res.json()) as BulkResult;
			if (!active) return;

			if (result.failed.length === 0) {
				await revalidate();
				if (!active) return;
				onAdded();
				return;
			}

			actionError = `Added ${result.succeeded} of ${result.requested} ${itemsWord}; ${result.failed.length} failed.`;
			await revalidate();
			if (!active) return;
			await loadLists(true);
		} catch {
			if (active) actionError = `Failed to add ${itemsWord} to reading list.`;
		} finally {
			if (active) {
				pendingId = null;
				void restoreFocus(focusTarget);
			}
		}
	}

	async function createList(event: SubmitEvent) {
		event.preventDefault();
		if (loading || creating || pendingId !== null) return;

		const focusTarget = captureFocus();
		actionError = null;
		creating = true;

		try {
			const res = await fetch('/api/reading-lists', {
				method: 'POST',
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify({ name: newListName.trim() })
			});
			if (!active) return;

			if (!res.ok) {
				actionError = await errorMessage(res, 'Failed to create reading list.');
				return;
			}

			const created = (await res.json()) as ReadingList;
			if (!active) return;
			newListName = '';

			if (singleMode && itemId !== undefined) {
				try {
					const addRes = await fetch(
						`/api/reading-lists/${encodeURIComponent(created.id)}/${itemPath}/${encodeURIComponent(itemId)}`,
						{ method: 'PUT' }
					);
					if (!active) return;

					if (!addRes.ok) {
						actionError = await errorMessage(addRes, `Failed to add ${itemWord} to reading list.`);
						if (active) await loadLists(true);
						return;
					}

					// Preserve the committed list locally if the follow-up reload fails.
					lists = [
						...lists,
						{
							...created,
							contains: true,
							archive_count: kind === 'archive' ? 1 : 0,
							imageset_count: kind === 'imageset' ? 1 : 0
						}
					];
					await revalidate();
					if (!active) return;
					await loadLists(true);
				} catch {
					if (active) {
						actionError = `Failed to add ${itemWord} to reading list.`;
						await loadLists(true);
					}
				}
				return;
			}

			if (itemIds !== undefined) {
				const createdList: ArchiveReadingList = { ...created, contains: false };
				lists = [...lists, createdList];
				await addToBulkList(createdList, focusTarget);
			}
		} catch {
			if (active) actionError = 'Failed to create reading list.';
		} finally {
			if (active) {
				creating = false;
				void restoreFocus(focusTarget);
			}
		}
	}
</script>

<Dialog.Content
	class="sm:max-w-md"
	showCloseButton={!mutating}
	onEscapeKeydown={(event) => {
		if (mutating) event.preventDefault();
	}}
	onInteractOutside={(event) => {
		if (mutating) event.preventDefault();
	}}
	onCloseAutoFocus={(event) => {
		const target = returnFocusTo?.();
		if (!target?.isConnected) return;

		event.preventDefault();
		target.focus();
	}}
>
	<Dialog.Header>
		<Dialog.Title>Add to reading list</Dialog.Title>
		<Dialog.Description>
			{#if singleMode}
				Choose the reading lists this {itemWord} belongs to.
			{:else}
				Add {selectedCount} selected {selectedCount === 1 ? itemWord : itemsWord} to a reading list.
			{/if}
		</Dialog.Description>
	</Dialog.Header>

	<div class="max-h-[50vh] overflow-y-auto" bind:this={listRegion}>
		{#if loading}
			<p class="py-2 text-muted-foreground">Loading reading lists…</p>
		{:else if loadError}
			<div class="flex items-center justify-between gap-2 py-2">
				<p class="text-destructive">{loadError}</p>
				<Button type="button" variant="outline" size="sm" onclick={() => void loadLists()}>
					Retry
				</Button>
			</div>
		{:else if lists.length === 0}
			<p class="py-2 text-muted-foreground">
				No reading lists yet. Create one below to group archives and image sets.
			</p>
		{:else if singleMode}
			<div class="flex flex-col gap-1">
				{#each lists as list (list.id)}
					{@const checkboxId = `reading-list-${list.id}`}
					<div class="flex items-center gap-2 rounded-md border px-3 py-2">
						<Checkbox
							id={checkboxId}
							bind:checked={list.contains}
							disabled={busy}
							aria-label={`${list.contains ? 'Remove from' : 'Add to'} ${list.name}`}
							onCheckedChange={(checked) => void toggleList(list, checked)}
						/>
						<label
							for={checkboxId}
							class="flex flex-1 cursor-pointer items-center justify-between gap-2"
						>
							<span class="truncate">{list.name}</span>
							<span class="shrink-0 text-muted-foreground">
								{list.archive_count + list.imageset_count}
								{list.archive_count + list.imageset_count === 1 ? 'item' : 'items'}
							</span>
						</label>
					</div>
				{/each}
			</div>
		{:else}
			<div class="flex flex-col gap-1">
				{#each lists as list (list.id)}
					<Button
						type="button"
						variant="outline"
						class="w-full justify-between"
						disabled={busy}
						onclick={() => void addToBulkList(list)}
					>
						<span class="truncate">{list.name}</span>
						<span class="shrink-0 text-muted-foreground">
							{list.archive_count + list.imageset_count}
							{list.archive_count + list.imageset_count === 1 ? 'item' : 'items'}
						</span>
					</Button>
				{/each}
			</div>
		{/if}

		{#if actionError}
			<p class="mt-2 text-sm text-destructive" role="alert">{actionError}</p>
		{/if}
	</div>

	<form class="border-t pt-3" onsubmit={createList}>
		<label for="new-reading-list-name" class="text-xs font-medium">New list</label>
		<div class="mt-1.5 flex gap-2">
			<Input
				id="new-reading-list-name"
				bind:value={newListName}
				maxlength={64}
				placeholder="List name"
				required
				disabled={busy}
			/>
			<Button type="submit" disabled={busy}>
				<Plus class="size-4" />
				{creating ? 'Creating…' : 'Create list'}
			</Button>
		</div>
	</form>

	<Dialog.Footer>
		<Button type="button" variant="outline" disabled={mutating} onclick={onClose}>Done</Button>
	</Dialog.Footer>
</Dialog.Content>

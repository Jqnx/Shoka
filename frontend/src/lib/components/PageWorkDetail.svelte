<script lang="ts">
	import type { Snippet } from 'svelte';
	import { resolve } from '$app/paths';
	import { enhance, applyAction } from '$app/forms';
	import { cn } from '$lib/utils.js';
	import ArchiveCover from '$lib/components/ArchiveCover.svelte';
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import { Separator } from '$lib/components/ui/separator';
	import { Checkbox } from '$lib/components/ui/checkbox';
	import { Label } from '$lib/components/ui/label';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import PageThumbnailGallery from '$lib/components/PageThumbnailGallery.svelte';
	import ReadingListDialog from '$lib/components/ReadingListDialog.svelte';
	import SourceLinks from '$lib/components/SourceLinks.svelte';
	import {
		BookOpen,
		ChevronLeft,
		Calendar,
		Ellipsis,
		RotateCcw,
		Check,
		Heart,
		ListPlus,
		Star,
		Trash2,
		ImageMinus,
		Images,
		FileText,
		Users,
		Tv,
		Sword,
		Tag
	} from '@lucide/svelte';
	import { progressPercent } from '$lib/progress';
	import type { ArchiveSourceLink, Progress } from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';

	type WorkDetailData = {
		id: string;
		title: string;
		summary: string | null;
		language: string | null;
		category: string | null;
		release_date: string | null;
		page_count: number;
		cover_page: number;
		created_at: string;
		updated_at: string;
		artists: string[] | null;
		tags: string[] | null;
		parodies: string[] | null;
		circles: string[] | null;
		characters: string[] | null;
		urls: ArchiveSourceLink[] | null;
		progress: Progress | null;
		is_favorited: boolean;
		rating: number | null;
		thumbs_ready: boolean;
	};

	let {
		kind,
		work,
		backHref,
		backLabel,
		fromParam,
		canDelete,
		canSetCover,
		canGenerateThumbnails,
		deleteAction,
		deleteNoun,
		deleteFileLabel,
		formError = null,
		artistHref,
		tagHref,
		circleHref,
		parodyHref,
		characterHref,
		headerExtras,
		menuExtras
	}: {
		kind: PageWorkKind;
		work: WorkDetailData;
		backHref: string;
		backLabel: string;
		fromParam: string | null;
		canDelete: boolean;
		canSetCover: boolean;
		canGenerateThumbnails: boolean;
		deleteAction: string;
		deleteNoun: string;
		deleteFileLabel: string;
		formError?: string | null;
		artistHref?: (name: string) => string | undefined;
		tagHref?: (name: string) => string | undefined;
		circleHref?: (name: string) => string | undefined;
		parodyHref?: (name: string) => string | undefined;
		characterHref?: (name: string) => string | undefined;
		headerExtras?: Snippet;
		menuExtras?: Snippet;
	} = $props();

	let markingRead = $state(false);
	let markingUnread = $state(false);
	let favoriting = $state(false);
	let settingRating = $state(false);
	let hoveredStar = $state<number | null>(null);
	let deleteDialogOpen = $state(false);
	let deleting = $state(false);
	let readingListOpen = $state(false);
	let readingListButton = $state<HTMLElement | null>(null);
	let deleteFileToo = $state(false);
	let resettingCover = $state(false);

	const detailPath = $derived(workKinds[kind].detailPath);
	const readHref = $derived(
		`${detailPath}/${work.id}/${work.progress && !work.progress.completed ? work.progress.current_page + 1 : 1}`
	);
	const readLabel = $derived(
		!work.progress ? 'Read' : work.progress.completed ? 'Read again' : 'Continue reading'
	);

	function formatDate(iso: string | null) {
		if (!iso) return null;
		return new Date(iso).toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'long',
			day: 'numeric'
		});
	}

	function taxonomyHref(
		resolver: ((name: string) => string | undefined) | undefined,
		name: string
	) {
		return resolver ? resolve(resolver(name) as `/${string}`) : undefined;
	}
</script>

<svelte:head>
	<title>{work.title} | Shoka</title>
</svelte:head>

<div class="mx-auto max-w-screen-xl px-4 py-8 sm:px-6">
	<a
		href={resolve(backHref as `/${string}`)}
		class="mb-6 inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
	>
		<ChevronLeft class="size-4" />
		{backLabel}
	</a>

	<div class="flex flex-col gap-8 md:flex-row">
		<div class="w-full shrink-0 md:w-56 lg:w-64">
			<div
				class="relative aspect-[2/3] w-full overflow-hidden rounded-lg border border-border bg-muted"
			>
				<ArchiveCover archive={work} {kind} alt={work.title} class="size-full object-cover" />
				{#if work.progress}
					<div class="absolute inset-x-0 top-0 h-1.5">
						<div
							class="h-full bg-sidebar-primary transition-all"
							style="width: {progressPercent(work.progress, work.page_count)}%"
						></div>
					</div>
				{/if}
			</div>

			<Button href={readHref} class="mt-4 w-full gap-2" size="lg">
				<BookOpen class="size-4" />
				{readLabel}
			</Button>

			{#if formError}
				<p class="mt-1.5 text-center text-xs text-destructive">{formError}</p>
			{/if}
		</div>

		<div class="min-w-0 flex-1">
			<div class="flex items-start justify-between gap-3">
				<h1 class="text-2xl leading-tight font-bold">{work.title}</h1>
				<div class="flex shrink-0 items-center gap-1.5">
					<form
						method="POST"
						action="?/toggleFavorite"
						use:enhance={() => {
							favoriting = true;
							return async ({ update }) => {
								favoriting = false;
								await update();
							};
						}}
					>
						<input type="hidden" name="favorited" value={work.is_favorited} />
						<Button
							type="submit"
							variant="outline"
							size="icon"
							disabled={favoriting}
							aria-label={work.is_favorited ? 'Remove from favorites' : 'Add to favorites'}
						>
							<Heart class={cn('size-4', work.is_favorited && 'fill-red-500 stroke-red-500')} />
						</Button>
					</form>
					<Button
						bind:ref={readingListButton}
						type="button"
						variant="outline"
						size="icon"
						aria-label="Add to reading list"
						onclick={() => (readingListOpen = true)}
					>
						<ListPlus class="size-4" />
					</Button>
					<ReadingListDialog
						bind:open={readingListOpen}
						{kind}
						itemId={work.id}
						returnFocusTo={() => readingListButton}
					/>
					{#if headerExtras}
						{@render headerExtras()}
					{/if}
					<DropdownMenu.Root>
						<DropdownMenu.Trigger>
							{#snippet child({ props })}
								<Button {...props} variant="outline" size="icon" aria-label="More actions">
									<Ellipsis class="size-4" />
								</Button>
							{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="w-auto min-w-44">
							<form
								method="POST"
								action="?/markRead"
								use:enhance={() => {
									markingRead = true;
									return async ({ update }) => {
										markingRead = false;
										await update();
									};
								}}
							>
								<input type="hidden" name="page_count" value={work.page_count} />
								<DropdownMenu.Item disabled={work.progress?.completed || markingRead}>
									{#snippet child({ props })}
										<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
											<Check />
											{markingRead ? 'Marking…' : 'Mark as read'}
										</button>
									{/snippet}
								</DropdownMenu.Item>
							</form>
							<form
								method="POST"
								action="?/markUnread"
								use:enhance={() => {
									markingUnread = true;
									return async ({ update }) => {
										markingUnread = false;
										await update();
									};
								}}
							>
								<DropdownMenu.Item disabled={!work.progress || markingUnread}>
									{#snippet child({ props })}
										<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
											<RotateCcw />
											{markingUnread ? 'Marking…' : 'Mark as unread'}
										</button>
									{/snippet}
								</DropdownMenu.Item>
							</form>
							{#if menuExtras}
								{@render menuExtras()}
							{/if}
							{#if canSetCover}
								<form
									method="POST"
									action="?/resetCover"
									use:enhance={() => {
										resettingCover = true;
										return async ({ update }) => {
											resettingCover = false;
											await update();
										};
									}}
								>
									<DropdownMenu.Item disabled={work.cover_page === 0 || resettingCover}>
										{#snippet child({ props })}
											<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
												<ImageMinus />
												{resettingCover ? 'Resetting…' : 'Reset cover'}
											</button>
										{/snippet}
									</DropdownMenu.Item>
								</form>
							{/if}
							{#if canDelete}
								<DropdownMenu.Separator />
								<DropdownMenu.Item
									variant="destructive"
									onSelect={() => {
										deleteFileToo = false;
										deleteDialogOpen = true;
									}}
								>
									<Trash2 />
									Delete
								</DropdownMenu.Item>
							{/if}
						</DropdownMenu.Content>
					</DropdownMenu.Root>

					<AlertDialog.Root bind:open={deleteDialogOpen}>
						<AlertDialog.Content>
							<AlertDialog.Header>
								<AlertDialog.Title>Delete "{work.title}"?</AlertDialog.Title>
								<AlertDialog.Description>
									This removes the {deleteNoun} from Shoka, including its reading progress, favorite,
									and rating.
								</AlertDialog.Description>
							</AlertDialog.Header>
							<form
								method="POST"
								action="?/{deleteAction}"
								use:enhance={() => {
									deleting = true;
									return async ({ result }) => {
										deleting = false;
										await applyAction(result);
									};
								}}
							>
								<input type="hidden" name="delete_file" value={String(deleteFileToo)} />
								<input type="hidden" name="from" value={fromParam ?? ''} />
								<div class="flex items-center gap-2 py-2">
									<Checkbox id="delete-{kind}-file-checkbox" bind:checked={deleteFileToo} />
									<Label for="delete-{kind}-file-checkbox">{deleteFileLabel}</Label>
								</div>
								<AlertDialog.Footer>
									<AlertDialog.Cancel type="button">Cancel</AlertDialog.Cancel>
									<AlertDialog.Action type="submit" variant="destructive" disabled={deleting}>
										{deleting ? 'Deleting…' : 'Delete'}
									</AlertDialog.Action>
								</AlertDialog.Footer>
							</form>
						</AlertDialog.Content>
					</AlertDialog.Root>
				</div>
			</div>

			{#if work.artists?.length}
				<p class="mt-1 text-base text-muted-foreground">
					{#if artistHref}
						{#each work.artists as artist, i (artist)}
							{@const href = artistHref(artist)}
							{#if href !== undefined}
								<a
									href={resolve(href as `/${string}`)}
									class="hover:text-foreground hover:underline">{artist}</a
								>
							{:else}
								{artist}
							{/if}{i < work.artists.length - 1 ? ', ' : ''}
						{/each}
					{:else}
						{work.artists.join(', ')}
					{/if}
				</p>
			{/if}

			<div
				role="group"
				aria-label="Rating"
				class="mt-2 flex items-center gap-0.5"
				onmouseleave={() => (hoveredStar = null)}
			>
				{#each [1, 2, 3, 4, 5] as n (n)}
					<form
						method="POST"
						action={work.rating === n ? '?/clearRating' : '?/setRating'}
						use:enhance={() => {
							settingRating = true;
							return async ({ update }) => {
								settingRating = false;
								await update();
							};
						}}
					>
						{#if work.rating !== n}
							<input type="hidden" name="rating" value={n} />
						{/if}
						<button
							type="submit"
							disabled={settingRating}
							class="p-0.5 text-muted-foreground transition-colors hover:text-primary disabled:opacity-50"
							aria-label="Rate {n} star{n === 1 ? '' : 's'}"
							onmouseenter={() => (hoveredStar = n)}
						>
							<Star
								class={cn(
									'size-5',
									(hoveredStar ?? work.rating ?? 0) >= n
										? 'fill-primary stroke-primary'
										: 'fill-none'
								)}
							/>
						</button>
					</form>
				{/each}
			</div>

			<div class="mt-3 flex flex-wrap items-center gap-2">
				{#if work.category}
					<Badge variant="secondary" class="h-6">{work.category}</Badge>
				{/if}
				{#if work.language}
					<Badge variant="outline" class="h-6">{work.language}</Badge>
				{/if}
				<Badge variant="outline" class="h-6 gap-1">
					{#if kind === 'imageset'}
						<Images class="size-3" />
					{:else}
						<FileText class="size-3" />
					{/if}
					{work.page_count} pages
				</Badge>
				<SourceLinks links={work.urls} />
			</div>

			{#if work.summary}
				<p class="mt-4 text-sm leading-relaxed text-muted-foreground">{work.summary}</p>
			{/if}

			<Separator class="my-5" />

			<dl class="grid grid-cols-1 gap-y-3 text-sm sm:grid-cols-2">
				{#if work.release_date}
					<div class="flex items-start gap-2">
						<Calendar class="mt-0.5 size-4 shrink-0 text-muted-foreground" />
						<div>
							<dt class="text-xs text-muted-foreground">Released</dt>
							<dd>{formatDate(work.release_date)}</dd>
						</div>
					</div>
				{/if}
				{#if work.circles?.length}
					{#if circleHref}
						<div class="flex items-start gap-2">
							<Users class="mt-0.5 size-4 shrink-0 text-muted-foreground" />
							<div>
								<dt class="text-xs text-muted-foreground">Circle</dt>
								<dd class="flex flex-wrap gap-x-1">
									{#each work.circles as circle, i (circle)}
										<a href={taxonomyHref(circleHref, circle)} class="hover:underline"
											>{circle}{i < work.circles.length - 1 ? ',' : ''}</a
										>
									{/each}
								</dd>
							</div>
						</div>
					{:else}
						<div>
							<dt class="text-xs text-muted-foreground">Circle</dt>
							<dd>{work.circles.join(', ')}</dd>
						</div>
					{/if}
				{/if}
				{#if work.parodies?.length}
					{#if parodyHref}
						<div class="flex items-start gap-2">
							<Tv class="mt-0.5 size-4 shrink-0 text-muted-foreground" />
							<div>
								<dt class="text-xs text-muted-foreground">Parody</dt>
								<dd class="flex flex-wrap gap-x-1">
									{#each work.parodies as parody, i (parody)}
										<a href={taxonomyHref(parodyHref, parody)} class="hover:underline"
											>{parody}{i < work.parodies.length - 1 ? ',' : ''}</a
										>
									{/each}
								</dd>
							</div>
						</div>
					{:else}
						<div>
							<dt class="text-xs text-muted-foreground">Parody</dt>
							<dd>{work.parodies.join(', ')}</dd>
						</div>
					{/if}
				{/if}
				{#if work.characters?.length}
					{#if characterHref}
						<div class="flex items-start gap-2">
							<Sword class="mt-0.5 size-4 shrink-0 text-muted-foreground" />
							<div>
								<dt class="text-xs text-muted-foreground">Characters</dt>
								<dd class="flex flex-wrap gap-x-1">
									{#each work.characters as character, i (character)}
										<a href={taxonomyHref(characterHref, character)} class="hover:underline"
											>{character}{i < work.characters.length - 1 ? ',' : ''}</a
										>
									{/each}
								</dd>
							</div>
						</div>
					{:else}
						<div>
							<dt class="text-xs text-muted-foreground">Characters</dt>
							<dd>{work.characters.join(', ')}</dd>
						</div>
					{/if}
				{/if}
			</dl>

			{#if work.tags?.length}
				<div class="mt-5">
					<div class="mb-2 flex items-center gap-1.5 text-xs text-muted-foreground">
						{#if tagHref}<Tag class="size-3.5" />{/if}
						Tags
					</div>
					<div class="flex flex-wrap gap-1.5">
						{#if tagHref}
							{#each work.tags as tag (tag)}
								<a href={taxonomyHref(tagHref, tag)}>
									<Badge variant="secondary" class="cursor-pointer text-xs hover:bg-secondary/80"
										>{tag}</Badge
									>
								</a>
							{/each}
						{:else}
							{#each work.tags as tag (tag)}
								<Badge variant="secondary" class="text-xs">{tag}</Badge>
							{/each}
						{/if}
					</div>
				</div>
			{/if}

			<Separator class="my-5" />

			<p class="text-xs text-muted-foreground">
				Added {formatDate(work.created_at)}
				{#if work.updated_at !== work.created_at}
					· Updated {formatDate(work.updated_at)}
				{/if}
			</p>
		</div>
	</div>

	<Separator class="my-8" />

	<PageThumbnailGallery
		itemId={work.id}
		{kind}
		pageCount={work.page_count}
		thumbsReady={work.thumbs_ready}
		coverPage={work.cover_page}
		{canSetCover}
		{canGenerateThumbnails}
	/>
</div>

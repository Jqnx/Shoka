<script lang="ts">
	import { ChevronRight, Folder, FolderOpen, Pause, Play } from '@lucide/svelte';
	import { Button } from '$lib/components/ui/button/index.js';
	import AudioTrackList from '$lib/components/AudioTrackList.svelte';
	import { cn } from '$lib/utils.js';
	import { player, sourceFromAudio } from '$lib/player.svelte';
	import type { Audio, AudioTrack } from '$lib/types';

	let { audio, defaultFolder }: { audio: Audio; defaultFolder: string } = $props();

	// Version folder the explorer opens on when the library has no matching
	// preference. Works commonly ship the take with sound effects as
	// "SEあり" or "01_WAV/SEあり".
	const PREFERRED_FOLDER = 'SEあり';

	type FolderNode = {
		/** Full path relative to the work root; "" is the root. */
		path: string;
		name: string;
		/** Tracks directly inside this folder (never its subfolders). */
		tracks: AudioTrack[];
		children: FolderNode[];
	};

	// buildTree keeps folders apart by their full relative path: a work that
	// nests 01_WAV/SEあり and 01_WAV/SEなし yields two separate nodes, so their
	// tracks can never be listed or played together. Sibling order follows the
	// first track seen under each folder, which is the API's natural path order,
	// not an independent folder-name sort.
	function buildTree(tracks: AudioTrack[]): FolderNode {
		const root: FolderNode = { path: '', name: '', tracks: [], children: [] };

		for (const track of tracks) {
			let node = root;
			let path = '';

			for (const segment of track.folder.split('/').filter(Boolean)) {
				path = path === '' ? segment : `${path}/${segment}`;

				let child = node.children.find((candidate) => candidate.path === path);
				if (!child) {
					child = { path, name: segment, tracks: [], children: [] };
					node.children.push(child);
				}

				node = child;
			}

			node.tracks.push(track);
		}

		return root;
	}

	const tree = $derived(buildTree(audio.tracks));

	const folders = $derived.by(() => {
		const all: FolderNode[] = [];

		const walk = (node: FolderNode) => {
			for (const child of node.children) {
				all.push(child);
				walk(child);
			}
		};

		walk(tree);

		return all;
	});

	function trackCount(node: FolderNode): number {
		return node.tracks.length + node.children.reduce((sum, child) => sum + trackCount(child), 0);
	}

	// resolveDefaultFolder prefers the library's configured folder, matched by
	// full path, then by exact folder name, then by name fragment (a stored
	// "SEなし" still lands on 01_WAV/02_水音系SEなし). With no match it opens the
	// first SEあり folder, which is what most works ship, and finally the first
	// folder that has tracks. Each pass is separate so a fragment can never
	// outrank an exact match found later in scan order.
	function resolveDefaultFolder(): string {
		const preferred = defaultFolder.trim();

		if (preferred !== '') {
			const exactPath = folders.find((node) => node.path === preferred);
			if (exactPath) return exactPath.path;

			const exactName = folders.filter((node) => node.name === preferred);
			if (exactName.length > 0) return preferWithTracks(exactName);

			const fragment = folders.filter((node) => node.name.includes(preferred));
			if (fragment.length > 0) return preferWithTracks(fragment);
		}

		const marked = folders.filter(
			(node) => node.name.includes(PREFERRED_FOLDER) && node.tracks.length > 0
		);
		if (marked.length > 0) return marked[0].path;

		return folders.find((node) => node.tracks.length > 0)?.path ?? '';
	}

	// preferWithTracks picks the first candidate that holds tracks, falling back
	// to the first candidate when all of them are structural parents.
	function preferWithTracks(nodes: FolderNode[]): string {
		return (nodes.find((node) => node.tracks.length > 0) ?? nodes[0]).path;
	}

	const initialFolder = $derived(resolveDefaultFolder());

	// null means "no pick yet"; the computed default stays live until the
	// visitor clicks a folder. "" is a real selection (the work root), so it
	// cannot share the sentinel.
	let picked = $state<string | null>(null);

	const activePath = $derived(
		picked !== null && (picked === '' || folders.some((node) => node.path === picked))
			? picked
			: initialFolder
	);

	const activeNode = $derived(
		activePath === '' ? tree : (folders.find((node) => node.path === activePath) ?? tree)
	);
	const activeTracks = $derived(activeNode.tracks);

	// Expanded state is an override map: absent means "expanded when it is an
	// ancestor of the default folder", which keeps the default version open
	// without seeding state from a derived value.
	let expanded = $state<Record<string, boolean>>({});

	function isExpanded(path: string): boolean {
		const override = expanded[path];
		if (override !== undefined) return override;

		return initialFolder === path || initialFolder.startsWith(`${path}/`);
	}

	function toggle(path: string) {
		expanded[path] = !isExpanded(path);
	}

	const sourceIsCurrent = $derived(player.isCurrent(audio.id, audio.updated_at, activePath));
	// Stop hides the player but keeps the source; the work page must not show
	// that retained track as active until the bar is visible again.
	const showsActive = $derived(player.barVisible && sourceIsCurrent);
	const activeIndex = $derived(showsActive ? player.trackIndex : null);
	const playingHere = $derived(showsActive && player.playing);

	const breadcrumb = $derived(activePath === '' ? 'Top level' : activePath.split('/').join(' / '));

	function selectFolder(path: string) {
		if (path === activePath) return;

		picked = path;

		// Reveal the selection in the tree: expand its ancestors and itself.
		let prefix = '';
		for (const segment of path.split('/').filter(Boolean)) {
			prefix = prefix === '' ? segment : `${prefix}/${segment}`;
			expanded[prefix] = true;
		}
	}

	function toggleFolder() {
		if (activeTracks.length === 0) return;

		if (sourceIsCurrent) player.toggle();
		else player.playSource(sourceFromAudio(audio, activePath), activeTracks[0].index);
	}

	function selectTrack(index: number) {
		if (player.isCurrent(audio.id, audio.updated_at, activePath, index)) player.toggle();
		else player.playSource(sourceFromAudio(audio, activePath), index);
	}
</script>

{#snippet folderBranch(nodes: FolderNode[])}
	{#each nodes as node (node.path)}
		{@const isActive = activePath === node.path}
		{@const hasChildren = node.children.length > 0}
		{@const open = isExpanded(node.path)}
		<li>
			<div class="flex items-center">
				{#if hasChildren}
					<button
						type="button"
						class="flex size-5 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
						aria-expanded={open}
						aria-label="{open ? 'Collapse' : 'Expand'} {node.name}"
						onclick={() => toggle(node.path)}
					>
						<ChevronRight class={cn('size-3.5 transition-transform', open && 'rotate-90')} />
					</button>
				{:else}
					<span class="size-5 shrink-0"></span>
				{/if}

				<button
					type="button"
					class="flex min-w-0 flex-1 items-center gap-2 rounded px-1.5 py-1.5 text-left transition-colors {isActive
						? 'bg-muted font-medium text-foreground'
						: 'text-muted-foreground hover:bg-muted/50 hover:text-foreground'}"
					aria-current={isActive ? 'true' : undefined}
					onclick={() => selectFolder(node.path)}
				>
					{#if hasChildren && open}
						<FolderOpen class="size-4 shrink-0" />
					{:else}
						<Folder class="size-4 shrink-0" />
					{/if}
					<span class="min-w-0 flex-1 truncate" title={node.name}>{node.name}</span>
					{#if node.tracks.length > 0}
						<span class="shrink-0 text-xs tabular-nums opacity-70">
							{node.tracks.length}
						</span>
					{/if}
				</button>
			</div>
			{#if hasChildren && open}
				<ul class="ps-3">
					{@render folderBranch(node.children)}
				</ul>
			{/if}
		</li>
	{/each}
{/snippet}

{#if audio.tracks.length === 0}
	<p class="text-sm text-muted-foreground">No audio files.</p>
{:else}
	<div class="grid gap-4 md:grid-cols-[minmax(0,17rem)_minmax(0,1fr)]">
		<nav
			aria-label="Work folders"
			class="max-h-[60vh] overflow-auto rounded-md border border-border p-1"
		>
			<ul class="text-sm">
				{#if tree.tracks.length > 0}
					<li>
						<button
							type="button"
							class="flex w-full items-center gap-2 rounded px-2 py-1.5 text-left transition-colors {activePath ===
							''
								? 'bg-muted font-medium text-foreground'
								: 'text-muted-foreground hover:bg-muted/50 hover:text-foreground'}"
							aria-current={activePath === '' ? 'true' : undefined}
							onclick={() => selectFolder('')}
						>
							<Folder class="size-4 shrink-0" />
							<span class="min-w-0 flex-1 truncate" title={audio.title}>{audio.title}</span>
							<span class="shrink-0 text-xs tabular-nums opacity-70">
								{tree.tracks.length}
							</span>
						</button>
					</li>
				{/if}

				{@render folderBranch(tree.children)}
			</ul>
		</nav>

		<div class="min-w-0">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<div class="min-w-0">
					<p class="truncate text-sm font-medium">
						{activePath === '' ? 'Top level' : activeNode.name}
					</p>
					<p class="truncate text-xs text-muted-foreground">
						{breadcrumb}
						{#if activeTracks.length > 0}
							· {activeTracks.length}
							{activeTracks.length === 1 ? 'file' : 'files'}
						{/if}
					</p>
				</div>

				<Button size="sm" onclick={toggleFolder} disabled={activeTracks.length === 0}>
					{#if playingHere}
						<Pause class="size-3.5" />
						Pause
					{:else}
						<Play class="size-3.5" />
						Play
					{/if}
				</Button>
			</div>

			{#if activeNode.children.length > 0}
				<ul class="mt-3 divide-y divide-border rounded-md border border-border">
					{#each activeNode.children as child (child.path)}
						<li>
							<button
								type="button"
								class="flex w-full items-center gap-2 px-3 py-2 text-left text-sm text-muted-foreground transition-colors hover:bg-muted/50 hover:text-foreground"
								onclick={() => selectFolder(child.path)}
							>
								<Folder class="size-4 shrink-0" />
								<span class="min-w-0 flex-1 truncate" title={child.name}>{child.name}</span>
								<span class="shrink-0 text-xs tabular-nums">
									{trackCount(child)}
									{trackCount(child) === 1 ? 'track' : 'tracks'}
								</span>
								<ChevronRight class="size-3.5 shrink-0" />
							</button>
						</li>
					{/each}
				</ul>
			{/if}

			{#if activeTracks.length > 0}
				<AudioTrackList
					tracks={activeTracks}
					{activeIndex}
					playing={player.playing}
					onSelect={selectTrack}
					class="mt-3"
				/>
			{:else if activeNode.children.length === 0}
				<p class="mt-3 text-sm text-muted-foreground">No audio files in this folder.</p>
			{:else}
				<p class="mt-3 text-xs text-muted-foreground">
					This folder holds no audio files of its own — open a subfolder.
				</p>
			{/if}
		</div>
	</div>
{/if}

<script lang="ts">
	import PageWorkReader from '$lib/components/PageWorkReader.svelte';

	let { data } = $props();
</script>

<PageWorkReader
	kind="imageset"
	work={data.imageset}
	settings={data.settings}
	favoritePages={data.favoritePages}
	initialPage={data.initialPage}
	canSetCover={data.canSetCover}
/>

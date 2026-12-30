<script lang="ts">
	// Where a bank's own page sends the browser back (ADR 0029). The query is the server's to read.
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api } from '#lib/api/client.js';
	import FormError from '#lib/components/app/form-error.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { undecidedCount } from '#lib/connections/mapping.js';
	import { pageTitle, t } from '#lib/i18n/index.svelte.js';
	import { request } from '#lib/ledger/request.js';

	let error = $state('');
	let cancelled = $state(false);

	async function finish() {
		const query = page.url.search.slice(1);
		const list = resolve('/(app)/settings/connections');
		if (!query) {
			await goto(list, { replaceState: true });
			return;
		}
		const res = await request(api.POST('/connections/bank-logins/finish', { body: { query } }));
		if (!res.ok) {
			error = res.message;
			return;
		}
		const bank = res.data.connection;
		if (!bank) {
			cancelled = true;
			return;
		}
		if (undecidedCount(bank) > 0) {
			const path = resolve('/(app)/settings/connections/[connectionId]', {
				connectionId: bank.id
			});
			// eslint-disable-next-line svelte/no-navigation-without-resolve -- path is resolved, only the query is added
			await goto(`${path}?new=1`, { replaceState: true });
			return;
		}
		// a new login to a known bank: catch up; the list tells if that fails
		await request(
			api.POST('/connections/{connectionId}/sync', { params: { path: { connectionId: bank.id } } })
		);
		await goto(list, { replaceState: true });
	}
	void finish();
</script>

<svelte:head>
	<title>{pageTitle(t('bank.return.title'))}</title>
</svelte:head>

<h1 class="mb-6 text-3xl font-semibold tracking-tight">{t('bank.return.title')}</h1>
{#if error || cancelled}
	<FormError message={error} />
	{#if cancelled}
		<p class="mb-4 text-sm">{t('bank.return.cancelled')}</p>
	{/if}
	<Button variant="outline" href={resolve('/(app)/settings/connections')}>
		{t('bank.return.back')}
	</Button>
{:else}
	<p class="text-sm text-muted-foreground">{t('bank.return.working')}</p>
{/if}

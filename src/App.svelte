<script lang="ts">
  import { onMount } from 'svelte';
  import { app } from './lib/app-controller';
  import { initApp, destroyApp } from './lib/app-init';
  import { ui } from './lib/state.svelte';
  import { p2pQuakeService } from './lib/services/p2p-quake.svelte';
  import { wolfxEewService, getEewId } from './lib/services/wolfx-eew.svelte';
  import { notificationService } from './lib/services/notification.svelte';
  import { groupHistoryList } from './lib/quake/history-group';
  import { isActiveEEW } from './lib/quake/quake-utils';

  import TopBar from './lib/components/TopBar.svelte';
  import MapTools from './lib/components/MapTools.svelte';
  import ToolsModal from './lib/components/ToolsModal.svelte';
  import EewBanner from './lib/components/EewBanner.svelte';
  import QuakeDetailPanel from './lib/components/QuakeDetailPanel.svelte';
  import HistoryDrawer from './lib/components/HistoryDrawer.svelte';
  import Legend from './lib/components/Legend.svelte';
  import { VIEW } from './lib/config';
  import { t } from './lib/i18n/i18n';

  let mapEl: HTMLElement | undefined = $state();
  let showTools = $state(false);

  // 브라우저 탭 제목도 로케일 따라감
  $effect(() => {
    document.title = t('지진 모니터');
  });

  const processedHistoryList = $derived(groupHistoryList(p2pQuakeService.p2pHistoryList, ui.groupUnknown));
  const showLegend = $derived(ui.activeTab !== 'realtime');
  const visibleEews = $derived(wolfxEewService.activeList.filter((e) => isActiveEEW(e)));

  function onToggleGroup(key: string, event: Event) {
    event.stopPropagation();
    ui.expandedGroupKeys[key] = !ui.expandedGroupKeys[key];
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' && ui.isCleanMode) app.exitCleanMode();
  }

  onMount(() => {
    if (mapEl) initApp(mapEl);
    return () => destroyApp();
  });
</script>

<svelte:window onkeydown={onKeydown} />

<!-- h-dvh: 모바일 브라우저 주소창 뒤 영역을 100vh가 포함해 하단 고정 패널이 가려짐 — dvh로 가시 영역에 맞춤 -->
<div class="relative w-full h-dvh overflow-hidden bg-slate-50 text-zinc-800 dark:bg-zinc-950 dark:text-zinc-100 transition-colors duration-300">
  <div bind:this={mapEl} class="w-full h-full"></div>

  {#if ui.isMapLoading}
    <div class="absolute inset-0 z-10 flex items-center justify-center pointer-events-none" role="status" aria-label={t('지도 로딩 중...')}>
      <div class="flex items-center gap-2 rounded-lg border border-zinc-200 bg-white/90 px-3 py-2 text-xs font-bold text-zinc-600 shadow-sm dark:border-zinc-700 dark:bg-zinc-900/90 dark:text-zinc-300">
        <span class="w-3.5 h-3.5 rounded-full border-2 border-zinc-300 border-t-zinc-600 animate-spin dark:border-zinc-600 dark:border-t-zinc-200"></span>
        {t('지도 로딩 중...')}
      </div>
    </div>
  {/if}

  {#if notificationService.feedback}
    <div class="absolute bottom-16 left-1/2 -translate-x-1/2 z-40 max-w-[90vw] rounded-lg border border-zinc-200 bg-white px-3 py-2 text-xs font-bold text-zinc-700 shadow-md dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-200" role="status">
      {notificationService.feedback}
    </div>
  {/if}

  {#if !ui.isCleanMode}
    <TopBar
      activeTab={ui.activeTab}
      historyCount={p2pQuakeService.p2pHistoryList.length}
      historyOpen={ui.isHistoryOpen}
      latestTime={ui.latestTime}
      sseConnected={ui.sseConnected}
      isDarkMode={ui.isDarkMode}
      notificationPermission={notificationService.permission}
      notificationEnabled={notificationService.isEnabled}
      onTabChange={(t) => app.setTab(t)}
      onToggleHistory={() => (ui.isHistoryOpen = !ui.isHistoryOpen)}
      onToggleNotification={() => notificationService.toggleEnabled()}
      onToggleDarkMode={() => app.toggleDarkMode()}
    />

    <MapTools
      activeTab={ui.activeTab}
      showWaveRings={ui.showWaveRings}
      intensityDisplayMode={ui.intensityDisplayMode}
      realtimeDataType={ui.realtimeDataType}
      onResetMapView={() => app.resetMapView()}
      onResetViewOnly={() => app.resetMapViewOnly()}
      onToggleWaveRings={() => app.toggleWaveRings()}
      onSetIntensityDisplayMode={(m) => app.setIntensityDisplayMode(m)}
      onSetRealtimeDataType={(t) => app.setRealtimeDataType(t)}
      onOpenTools={() => (showTools = true)}
    />

    {#if showLegend}
      <Legend />
    {/if}
  {/if}

  {#if showTools && !ui.isCleanMode}
    <ToolsModal
      hasDetectedGrids={ui.hasDetectedGrids}
      onTriggerEewSimulation={() => app.triggerEewSimulation()}
      onFocusDetectedGrid={() => app.focusOnDetectedGrid()}
      onFlyToLog={(center) => app.mapCtl?.flyTo({ center, ...VIEW.stationFly })}
      onClose={() => (showTools = false)}
    />
  {/if}

  <!-- EEW 배너는 클린 모드에서도 표시 (안전) — N개 동시 수신 시 스택 표시 -->
  {#if visibleEews.length > 0}
    <div class="absolute top-26 sm:top-14 left-1/2 -translate-x-1/2 z-30 pointer-events-none w-[92%] max-w-md flex flex-col gap-2">
      {#each visibleEews as item (getEewId(item))}
        <EewBanner
          eew={item}
          stacked
          onDismiss={() => wolfxEewService.dismiss(getEewId(item))}
          onFocusEew={() => { wolfxEewService.eewData = item; app.focusOnEew(); }}
          onFocusGrid={() => app.focusOnDetectedGrid()}
        />
      {/each}
    </div>
  {:else if wolfxEewService.eewData && isActiveEEW(wolfxEewService.eewData) && !wolfxEewService.isEewDismissed}
    <EewBanner
      eew={wolfxEewService.eewData}
      onDismiss={() => wolfxEewService.dismiss(getEewId(wolfxEewService.eewData!))}
      onFocusEew={() => app.focusOnEew()}
      onFocusGrid={() => app.focusOnDetectedGrid()}
    />
  {/if}

  {#if !ui.isCleanMode && ui.activeTab === 'earthquake'}
    <QuakeDetailPanel
      quake={p2pQuakeService.selectedQuake}
      stationMap={ui.stationMap}
      areaData={app.areaData}
      onFocusEpicenter={(item) => app.focusEpicenter(item)}
      onFocusStation={(st) => app.onFocusStation(st)}
    />
  {/if}

  {#if !ui.isCleanMode && ui.isHistoryOpen}
    <HistoryDrawer
      historyList={p2pQuakeService.p2pHistoryList}
      processedList={processedHistoryList}
      selectedQuake={p2pQuakeService.selectedQuake}
      groupUnknown={ui.groupUnknown}
      expandedGroupKeys={ui.expandedGroupKeys}
      onSelectQuake={(item) => app.selectQuakeFromHistory(item)}
      onToggleGroupUnknown={() => (ui.groupUnknown = !ui.groupUnknown)}
      onToggleGroup={onToggleGroup}
      onCloseDrawer={() => (ui.isHistoryOpen = false)}
      onLoadMore={() => app.loadMoreHistory()}
    />
  {/if}

  {#if ui.isCleanMode}
    <button
      onclick={() => app.exitCleanMode()}
      title={t('전체 지도 모드 종료')}
      class="absolute bottom-4 left-1/2 -translate-x-1/2 z-30 px-4 py-2 rounded-lg border border-zinc-700 bg-zinc-900 text-zinc-300 text-xs font-bold hover:text-white hover:bg-zinc-800 cursor-pointer animate-overlay-in">
      {t('전체 지도 보기 중 — 클릭 또는 ESC로 복귀')}
    </button>
  {:else if ui.hasDetectedGrids}
    <button
      onclick={() => app.focusOnDetectedGrid()}
      title={t('감지된 흔들림 격자로 이동')}
      class="absolute bottom-4 left-1/2 -translate-x-1/2 z-20 px-4 py-2 rounded-lg font-bold text-xs sm:text-sm cursor-pointer transition-colors bg-emerald-600 border border-emerald-500 text-white hover:bg-emerald-500 animate-pulse animate-overlay-in">
      {t('흔들림 감지 — 격자로 이동')}
    </button>
  {/if}
</div>

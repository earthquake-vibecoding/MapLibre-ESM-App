import { app } from './app-controller';
import { ui } from './state.svelte';
import { p2pQuakeService } from './services/p2p-quake.svelte';
import { loadAreaData } from './quake/area-data';
import { loadStations } from './quake/stations';
import { fetchSeismicData } from './detect/seismic';
import { Ticker } from './ticker';
import { createFeedHandlers, startQuakeFeed, stopQuakeFeed } from './quake/quake-feed';
import { dbg } from './debug';
import { KEYS } from './config';

// HMR/리마운트 시 이전 initApp이 아직 await 중일 수 있음 — 시퀀스로 판별해 폐기
let initSeq = 0;

export function destroyApp(): void {
  initSeq++;
  stopQuakeFeed();
  app.destroy();
}

export async function initApp(container: HTMLElement): Promise<void> {
  const seq = ++initSeq;
  try {
    const savedType = localStorage.getItem(KEYS.dataType);
    if (savedType === 'jma_s' || savedType === 'jma_b') ui.realtimeDataType = savedType;
  } catch {
    // ignore
  }

  const urlParams = new URLSearchParams(window.location.search);
  // 감지는 서버(detect-runner)가 담당 — ?detect=true 강제 세팅 폐지 (URL 깔끔)
  // DevTools 디버깅 핸들: window.__quake(전체 상태), window.__quakeLog(최근 로그). ?debug=1 → console 출력
  (window as any).__quakeDebug = urlParams.has('debug');
  (window as any).__quake = { ui, app };

  fetchSeismicData().then(data => {
    app.seismicData = data;
  });

  // LCP 단축 — 지역/관측소 데이터 fetch와 quake 피드를 맵 준비와 병렬 기동.
  // 핸들러·app 메서드는 전부 mapCtl null-guard라 맵이 없어도 안전(no-op). 패널은 맵 타일 대기 없이 p2p 응답만 기다림
  const areaPromise = loadAreaData();
  const stationPromise = loadStations();
  startQuakeFeed(createFeedHandlers(app), app);

  // maplibre(~970KB)는 별도 청크로 지연 로드 — 패널·피드는 맵 다운로드를 기다리지 않음
  try {
    const { createMapController } = await import('./map/map-controller');
    app.mapCtl = await createMapController(container);
  } catch (error) {
    console.warn('Failed to create map controller:', error);
    ui.isMapLoading = false;
  }
  if (seq !== initSeq) {
    // 대기 중에 destroy됨 — 새로 만든 맵이 있으면 회수하고 중단
    app.mapCtl?.destroy();
    return;
  }

  const [areaData, stationData] = await Promise.all([areaPromise, stationPromise]);
  if (seq !== initSeq) {
    app.mapCtl?.destroy();
    return;
  }
  app.areaData = areaData;
  app.geojson = stationData.geojson;
  app.stationsState = stationData.stationsState;

  // 피드가 맵보다 먼저 도착해 초기 갱신이 no-op여도 onMapReady가 selectedQuake로 재적용함
  if (app.mapCtl) {
    app.mapCtl.setInitialData('points', app.geojson);
    app.mapCtl.setInitialData('area-forecast', areaData.areaForecastGeoJSON);
    app.mapCtl.setTheme(ui.isDarkMode);
    app.mapCtl.ready.then(() => { ui.isMapLoading = false; onMapReady(); });
  }

  startTicker();
  startQuakeFeed(createFeedHandlers(app), app);
}

function onMapReady(): void {
  app.applySavedDetectedEvents();
  const current = p2pQuakeService.selectedQuake || p2pQuakeService.p2pQuakeData;
  if (current) {
    app.updateEpicenter(current);
    app.updateAreaIntensity(current);
  }
  app.updateDetectedEvents();
  app.updateVisibility();
}

function startTicker(): void {
  app.ticker = new Ticker(app);
  app.ticker.start();
}

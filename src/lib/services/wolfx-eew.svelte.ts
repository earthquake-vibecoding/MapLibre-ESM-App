import type { EEWMessage } from '../models';
import { TIMING } from '../config';
import { t } from '../i18n/i18n';

export function getEewId(eew: EEWMessage): string {
  return (eew as any).EventID || eew.OriginTime || 'default';
}

export class WolfxEewService {
  eewData = $state<EEWMessage | null>(null);
  eewMap = $state<Record<string, EEWMessage>>({});
  dismissedIds = $state<Record<string, boolean>>({});
  isEewDismissed = $state(false);

  get activeList(): EEWMessage[] {
    return Object.entries(this.eewMap)
      .filter(([id]) => !this.dismissedIds[id])
      .map(([, e]) => e);
  }

  dismiss(id?: string): void {
    if (id) {
      this.dismissedIds = { ...this.dismissedIds, [id]: true };
      if (this.eewData && getEewId(this.eewData) === id) {
        this.isEewDismissed = true;
      }
      return;
    }
    this.isEewDismissed = true;
    const next: Record<string, boolean> = {};
    for (const k of Object.keys(this.eewMap)) next[k] = true;
    this.dismissedIds = next;
  }

  /** SSE 'eew'(kind wolfx) 수신 — 구 WS handleMessage와 동일 매핑/필터/시뮬 가드. EEW 외 메시지는 null */
  mapWolfx(data: any): EEWMessage | null {
    if (!(data && (data.type === 'jma_eew' || data.Title || data.Hypocenter || data.CodeType === 'EEW'))) return null;
    const mappedEew: EEWMessage = {
      ...(data.EventID ? { EventID: String(data.EventID) } : {}),
      Title: data.Title || (data.isWarn ? '緊急地震速報 (警報)' : '緊急地震速報 (予報)'),
      Issue: { Status: data.Issue?.Status || (data.isFinal ? '最終報' : (data.Serial ? `第${data.Serial}報` : t('속보'))) },
      OriginTime: data.OriginTime || data.AnnouncedTime,
      ReportTime: data.ReportTime || new Date().toISOString(),
      ReportNum: data.Serial || 1,
      isFinal: !!data.isFinal,
      Hypocenter: data.Hypocenter || '不明',
      Latitude: typeof data.Latitude === 'number' ? data.Latitude : parseFloat(data.Latitude || 0),
      Longitude: typeof data.Longitude === 'number' ? data.Longitude : parseFloat(data.Longitude || 0),
      Magunitude: data.Magunitude || data.Magnitude || 0,
      Depth: typeof data.Depth === 'number' ? data.Depth : parseInt(String(data.Depth || 0).replace(/[^\d]/g, ''), 10),
      MaxIntensity: data.MaxIntensity || '不明',
      isWarn: !!data.isWarn,
      isCancel: !!data.isCancel
    } as EEWMessage;

    // 시뮬레이션 진행 중에는 실제 수신으로 덮지 않음
    const current = this.eewData;
    if (current && (current as any).isSimulation && Date.now() - ((current as any).simulationStartTime || 0) < TIMING.simGuardMs) return null;

    const id = getEewId(mappedEew);
    if (mappedEew.isCancel) {
      const nextMap = { ...this.eewMap };
      delete nextMap[id];
      this.eewMap = nextMap;
      if (current && getEewId(current) === id) {
        this.eewData = Object.values(nextMap)[0] ?? null;
      }
      return mappedEew;
    }

    this.eewMap = { ...this.eewMap, [id]: mappedEew };
    this.dismissedIds = { ...this.dismissedIds, [id]: false };
    this.eewData = mappedEew;
    this.isEewDismissed = false;
    return mappedEew;
  }
}

export const wolfxEewService = new WolfxEewService();

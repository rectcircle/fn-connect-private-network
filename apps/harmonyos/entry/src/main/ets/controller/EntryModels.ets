export interface EntrySettings { ip: string; ipVersion: string; source?: string; testedAt?: string; }
export interface EntryAddress { fixed?: string; separator?: string; family?: string; prefix?: string; suffix?: string; ip?: string; prefixes?: string[]; pending?: boolean; placeholder?: string; error?: string; }
export interface EntrySelection { fnId: string; mode: string; index: number; titles: string[]; description: string; available: boolean; editable: boolean; }
export interface EntryRow { id: string; ip: string; family?: string; location?: string; downloadMbps?: number; uploadMbps?: number; status: string; state?: string; detail?: string; eligible?: boolean; recommended?: boolean; }
export interface EntryStep { label: string; state: string; }
export interface EntryView { steps: EntryStep[]; scope: string; summary?: string; rows: EntryRow[]; }
export interface EntryRecord { at: string; reason: string; outcome: string; transition: string; detail?: string; metrics?: EntryRow; }
export interface EntryControls { selection: EntrySelection; editor: EntryAddress; familyTitles: string[]; editable: boolean; action: string; status?: string; current?: EntryRow; history: EntryRecord[]; progress?: EntryView; }
export interface EntrySnapshot { fnId: string; stage: string; testedAt: string; applyBlocked?: boolean; view: EntryView; controls: EntryControls; }
export interface EntryPreview { title: string; messages: string[]; action: string; review: boolean; }
export interface EntryEditPreview { editor: EntryAddress; settings: EntrySettings; previous: EntrySettings; changed: boolean; confirm: boolean; }
export interface EntryApplyRequest { fnId: string; settings: EntrySettings; expectedSettings?: EntrySettings; expectedReportAt?: string; manualAddress?: boolean; }
export interface EntryApplyPreview { title: string; message: string; changed: boolean; confirm: boolean; request: EntryApplyRequest; }

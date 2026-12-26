// TypeScript interfaces matching the Go API JSON response shapes.
// Field names use the exact JSON keys from internal/api/*.go structs.

/**
 * Whether a job's damaged content can be rebuilt from its par2 recovery
 * capacity. Mirrors job.RepairState in internal/job/repair.go, which is
 * the single derivation the abort gates also read.
 *
 * 'repairable' is the unsound direction of a byte-based proxy — it means "not
 * proven hopeless", never "proven repairable" — and 'unknown' means the job
 * carries par2 that was not recognized as recovery volumes, so its capacity is
 * unmeasured rather than absent. Neither is grounds for a red verdict.
 */
export type RepairState = 'intact' | 'repairable' | 'unknown' | 'no_capacity' | 'beyond_capacity';

export interface QueueSlot {
	index: number;
	nzo_id: string;
	filename: string;
	name: string;
	cat: string;
	priority: string;
	status: string;
	/** Whether this specific job carries IntentPause, independent of any
	 *  queue-wide pause. Used for per-job Pause/Resume controls, UNWANTED
	 *  hints, and duplicate-banner counts. */
	user_paused: boolean;
	script: string;
	password: string;
	size: string;
	sizeleft: string;
	mb: number;
	mbleft: number;
	bytes: number;
	remaining_bytes: number;
	percentage: string;
	pp: string;
	/** NZB segments the parser discarded as unusable at ingest time (rule 3:
	 *  a bad article/segment costs only its own bytes). Set once, never
	 *  cleared — it describes the ingested document, not runtime state. */
	ingest_anomaly?: string;
	/** Why the job is parked on a storage fault — a full disk, a wedged
	 *  mount — or absent when it is not. Render it; the backend has already
	 *  decided that the condition is one the user can act on, and it is
	 *  re-evaluated on an interval and when a job or the queue is resumed. A
	 *  fault verifying the job's files is lifted only by resuming that job. */
	stall_reason?: string;
	/** Why a permanent storage fault stopped the job (R20/R27). Live only
	 *  for the brief window before the job finalizes into history. */
	fail_reason?: string;
	/** Set once at ingest when the NZB's MD5 already existed in the active
	 *  queue (excluding failed/unrecoverable attempts) or in a non-Failed
	 *  history entry. Immutable afterward — it stays true regardless of
	 *  whether the job is later resumed, so pair it with live queue state
	 *  (e.g. status) rather than reading it alone. */
	duplicate_reason?: string;
	/** A queue-management note, set by three paths: a failed removal of a
	 *  finalized job from the queue, a job whose job_files structure could not
	 *  be restored, and a job held because its files could not be reconciled
	 *  at startup. */
	operational_error?: string;
	/** Bytes written: the encoded size of resolved articles. The key keeps its old name; it does not mean fsynced. */
	bytes_durable: number;
	progress_verified: boolean;
	/** True while hydration is actively reading back and verifying this job's
	 *  recorded files against disk (e.g., after a restart). */
	verifying_files?: boolean;
	failed_bytes: number;
	recovery_bytes: number;
	recovery_files: number;
	/** The backend's repairability verdict. Render it; do not re-derive it
	 *  from the byte figures above — doing that is what made this row
	 *  contradict the downloader twice. */
	repair_state: RepairState;
	current_stage: string;
	articles_remaining: number;
	in_flight_articles: number;
	eta_seconds: number;
	current_file: string;
	par2_held?: boolean;
	/** SABnzbd's label list. "UNWANTED" marks a job the unwanted-extension
	 *  check flagged; if it is paused, the user's resume approves it. */
	labels?: string[];
	files?: QueueFile[];
	direct_unpack?: DirectUnpackStatus;
}

export interface DirectUnpackStatus {
	active: boolean;
	current_set?: string;
	completed_volumes?: number;
	total_volumes?: number;
	success_sets?: string[];
	failed_sets?: string[];
	failed_reasons?: Record<string, string>;
}

export interface QueueFile {
	name: string;
	bytes: number;
	bytes_downloaded: number;
	state: 'queued' | 'downloading' | 'done' | 'failed' | 'held' | 'skipped';
	verified: boolean;
}

export interface QueueDetail {
	status: string;
	paused: boolean;
	noofslots: number;
	noofslots_total: number;
	limit: number;
	start: number;
	verifying_jobs?: number;
	slots: QueueSlot[];
}

export interface QueueResponse {
	status: boolean;
	queue: QueueDetail;
}

export interface HistoryStageLog {
	name: string;
	actions: string[];
}

export interface HistorySlot {
	nzo_id: string;
	name: string;
	nzb_name: string;
	status: string;
	category: string;
	script: string;
	fail_message: string;
	storage: string;
	path: string;
	size: string;
	bytes: number;
	downloaded: number;
	completeness: number;
	download_time: number;
	postproc_time: number;
	completed: number;
	stage_log: HistoryStageLog[];
	script_log: string;
	script_line: string;
	meta: string;
	url_info: string;
	/** The unwanted-extension state, numbered as SABnzbd does: 0 none,
	 *  1 blocked, 2 approved by the user. A Failed entry at 1 is one the
	 *  check refused, which "Retry anyway" approves. */
	unwanted_ext: number;
}

export interface HistoryDetail {
	noofslots: number;
	total_size: string;
	slots: HistorySlot[];
}

export interface HistoryResponse {
	status: boolean;
	history: HistoryDetail;
}

export interface WarningsResponse {
	status: boolean;
	warnings: string[];
}

export interface StatusResponse {
	status: boolean;
	error?: string;
}

export interface VersionResponse {
	status: boolean;
	version: string;
}

export interface ServerConfig {
	name: string;
	host: string;
	port: number;
	username: string;
	password: string;
	connections: number;
	ssl: boolean;
	ssl_verify: number;
	ssl_ciphers: string;
	priority: number;
	required: boolean;
	optional: boolean;
	retention: number;
	timeout: number;
	pipelining_requests: number;
	enable: boolean;
}

export interface CategoryConfig {
	name: string;
	pp: number;
	script: string;
	priority: number;
	dir: string;
	order: number;
}

export interface DownloadsConfig {
	bandwidth_max: string;
	bandwidth_perc: number;
	min_free_space: string;
	max_art_tries: number;
	max_art_opt: number;
	max_active_jobs: number;
	top_only: boolean;
	no_penalties: boolean;
	on_demand_par2: boolean;
	propagation_delay: number;
	replace_illegal_with: string;
	replace_spaces_with: string;
	strip_diacritics: boolean;
	cleanup_list: string[];
	unwanted_extensions: string[];
	unwanted_extensions_mode: 'blacklist' | 'whitelist';
	action_on_unwanted_extensions: 'off' | 'pause' | 'fail';
}

export interface FullConfig {
	general?: Record<string, unknown>;
	misc?: Record<string, unknown>;
	downloads: DownloadsConfig;
	postproc: Record<string, unknown>;
	servers: ServerConfig[];
	categories: CategoryConfig[];
}

export interface ConfigResponse {
	status: boolean;
	config: FullConfig;
}

// Server status debug panel types
export interface ConnSnapshot {
	index: number;
	/** The oldest article this connection has in hand; empty when idle. */
	article_id: string;
	subject: string;
	bytes: number;
	/** When the oldest in-hand article started — see `in_flight`, this spans decode time too. */
	since_unix: number;
	/**
	 * How many articles this connection's worker is handling right now, on
	 * the socket or being decoded. With `pipelining_requests > 1` a single
	 * connection holds several at once, and article_id/subject/bytes/
	 * since_unix describe only the oldest of them. 0 when idle.
	 *
	 * This is NOT a count of articles on the wire, and it can reach
	 * `2 * pipelining_requests`: the backend adds an entry before dialling
	 * and removes it after the body is decoded.
	 */
	in_flight: number;
	connected: boolean;
}

export interface ServerSnapshot {
	name: string;
	host: string;
	port: number;
	ssl: boolean;
	priority: number;
	pipelining: number;
	max_connections: number;
	active_conns: number;
	active: boolean;
	enabled: boolean;
	optional: boolean;
	required: boolean;
	penalty_until: number;
	bps: number;
	total_bytes: number;
	connections: ConnSnapshot[];
}

export interface ServerStatsResponse {
	servers: ServerSnapshot[];
}

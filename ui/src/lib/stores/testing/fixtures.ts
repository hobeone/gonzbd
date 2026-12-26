import type {
	ConfigResponse,
	DirectUnpackStatus,
	FullConfig,
	HistoryDetail,
	HistoryResponse,
	HistorySlot,
	QueueDetail,
	QueueFile,
	QueueResponse,
	QueueSlot
} from '#lib/types.js';

export function makeQueueFile(overrides?: Partial<QueueFile>): QueueFile {
	return {
		name: 'file.rar',
		bytes: 1000,
		bytes_downloaded: 0,
		state: 'queued',
		verified: true,
		...overrides
	};
}

export function makeDirectUnpackStatus(
	overrides?: Partial<DirectUnpackStatus>
): DirectUnpackStatus {
	return {
		active: false,
		...overrides
	};
}

export function makeQueueSlot(overrides?: Partial<QueueSlot>): QueueSlot {
	return {
		index: 0,
		nzo_id: '123',
		filename: 'Test.NZB',
		name: 'Test.NZB',
		cat: '*',
		priority: 'Normal',
		status: 'Downloading',
		user_paused: false,
		script: 'none',
		password: '',
		size: '100 MB',
		sizeleft: '50 MB',
		mb: 100,
		mbleft: 50,
		bytes: 104857600,
		remaining_bytes: 52428800,
		percentage: '50',
		pp: '3',
		bytes_durable: 0,
		progress_verified: true,
		failed_bytes: 0,
		recovery_bytes: 0,
		recovery_files: 0,
		repair_state: 'intact',
		current_stage: 'download',
		articles_remaining: 100,
		in_flight_articles: 0,
		eta_seconds: 0,
		current_file: '',
		...overrides
	};
}

export function makeQueueDetail(overrides?: Partial<QueueDetail>): QueueDetail {
	const slots = overrides?.slots ?? [];
	return {
		status: 'Downloading',
		paused: false,
		noofslots: slots.length,
		noofslots_total: slots.length,
		limit: 10,
		start: 0,
		slots,
		...overrides
	};
}

export function makeQueueResponse(
	overrides?: Partial<Omit<QueueResponse, 'queue'>> & { queue?: Partial<QueueDetail> }
): QueueResponse {
	const { queue, ...rest } = overrides ?? {};
	return {
		status: true,
		...rest,
		queue: makeQueueDetail(queue)
	};
}

export function makeHistorySlot(overrides?: Partial<HistorySlot>): HistorySlot {
	return {
		nzo_id: '456',
		name: 'Completed.Job',
		nzb_name: 'Completed.NZB',
		status: 'Completed',
		category: 'TV',
		script: 'none',
		fail_message: '',
		storage: '30 days',
		path: '/data/completed/job',
		size: '200 MB',
		bytes: 209715200,
		downloaded: 209715200,
		completeness: 100,
		download_time: 120,
		postproc_time: 30,
		completed: 1700000000,
		stage_log: [],
		script_log: '',
		script_line: '',
		meta: '',
		url_info: '',
		unwanted_ext: 0,
		...overrides
	};
}

export function makeHistoryDetail(overrides?: Partial<HistoryDetail>): HistoryDetail {
	const slots = overrides?.slots ?? [];
	return {
		noofslots: slots.length,
		total_size: '0 B',
		slots,
		...overrides
	};
}

export function makeHistoryResponse(
	overrides?: Partial<Omit<HistoryResponse, 'history'>> & { history?: Partial<HistoryDetail> }
): HistoryResponse {
	const { history, ...rest } = overrides ?? {};
	return {
		status: true,
		...rest,
		history: makeHistoryDetail(history)
	};
}

export function makeConfigResponse(
	overrides?: Partial<Omit<ConfigResponse, 'config'>> & { config?: Partial<FullConfig> }
): ConfigResponse {
	const { config, ...rest } = overrides ?? {};
	const baseConfig: FullConfig = {
		downloads: {
			bandwidth_max: '',
			bandwidth_perc: 100,
			min_free_space: '1G',
			max_art_tries: 3,
			max_art_opt: 0,
			max_active_jobs: 1,
			top_only: false,
			no_penalties: false,
			on_demand_par2: false,
			propagation_delay: 0,
			replace_illegal_with: '_',
			replace_spaces_with: '',
			strip_diacritics: false,
			cleanup_list: [],
			unwanted_extensions: [],
			unwanted_extensions_mode: 'blacklist',
			action_on_unwanted_extensions: 'off'
		},
		postproc: {},
		servers: [],
		categories: [],
		...(config?.misc !== undefined && config.general === undefined ? {} : { general: {} }),
		...config
	};
	return {
		status: true,
		...rest,
		config: baseConfig
	};
}

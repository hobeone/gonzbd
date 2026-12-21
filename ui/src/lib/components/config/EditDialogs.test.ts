import { render, screen, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, beforeEach } from 'vitest';

vi.mock('#lib/api.js', () => ({
	postAction: vi.fn().mockResolvedValue({ status: true }),
	fetchCategories: vi.fn().mockResolvedValue(['*', 'TV', 'Movies']),
	fetchScripts: vi.fn().mockResolvedValue(['cleanup.sh'])
}));

import ServerEditDialog from './ServerEditDialog.svelte';
import CategoryEditDialog from './CategoryEditDialog.svelte';

describe('ServerEditDialog', () => {
	beforeEach(() => vi.clearAllMocks());

	it('renders Add Server title when no server prop', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByText('Add Server')).toBeInTheDocument();
	});

	it('renders Edit Server title when server prop provided', () => {
		render(ServerEditDialog, {
			props: {
				open: true,
				server: {
					name: 'TestSrv',
					host: 'news.test.com',
					port: 119,
					username: '',
					password: '',
					connections: 8,
					ssl: false,
					ssl_verify: 2,
					ssl_ciphers: '',
					priority: 0,
					required: false,
					optional: true,
					retention: 0,
					timeout: 60,
					pipelining_requests: 2,
					enable: true
				},
				onsave: vi.fn()
			}
		});
		expect(screen.getByText('Edit Server')).toBeInTheDocument();
	});

	it('renders form fields: name, host, port, username, password', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByLabelText('Server Name')).toBeInTheDocument();
		expect(screen.getByLabelText('Host')).toBeInTheDocument();
		expect(screen.getByLabelText('Port')).toBeInTheDocument();
		expect(screen.getByLabelText('Username')).toBeInTheDocument();
		expect(screen.getByLabelText('Password')).toBeInTheDocument();
	});

	it('renders Connections and Priority fields', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByLabelText('Connections')).toBeInTheDocument();
		expect(screen.getByLabelText('Priority')).toBeInTheDocument();
	});

	it('renders SSL and Enabled checkboxes', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByText('SSL / TLS')).toBeInTheDocument();
		expect(screen.getByText('Enabled')).toBeInTheDocument();
	});

	it('renders Test Server, Cancel, Save buttons', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByText('Test Server')).toBeInTheDocument();
		expect(screen.getByText('Cancel')).toBeInTheDocument();
		expect(screen.getByText('Save')).toBeInTheDocument();
	});

	it('Save is disabled when host or name is empty', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		const saveBtn = screen.getByText('Save');
		expect(saveBtn).toBeDisabled();
	});

	it('does not render when closed', () => {
		render(ServerEditDialog, {
			props: { open: false, onsave: vi.fn() }
		});
		expect(screen.queryByText('Add Server')).not.toBeInTheDocument();
	});

	it('does not show Delete button when adding a new server', () => {
		render(ServerEditDialog, {
			props: { open: true, onsave: vi.fn(), ondelete: vi.fn() }
		});
		expect(screen.queryByText('Delete')).not.toBeInTheDocument();
	});

	it('shows Delete button when editing an existing server', () => {
		render(ServerEditDialog, {
			props: {
				open: true,
				server: {
					name: 'TestSrv',
					host: 'news.test.com',
					port: 119,
					username: '',
					password: '',
					connections: 8,
					ssl: false,
					ssl_verify: 2,
					ssl_ciphers: '',
					priority: 0,
					required: false,
					optional: true,
					retention: 0,
					timeout: 60,
					pipelining_requests: 2,
					enable: true
				},
				onsave: vi.fn(),
				ondelete: vi.fn()
			}
		});
		expect(screen.getByText('Delete')).toBeInTheDocument();
	});

	it('calls ondelete after confirmation', async () => {
		const ondelete = vi.fn();
		render(ServerEditDialog, {
			props: {
				open: true,
				server: {
					name: 'TestSrv',
					host: 'news.test.com',
					port: 119,
					username: '',
					password: '',
					connections: 8,
					ssl: false,
					ssl_verify: 2,
					ssl_ciphers: '',
					priority: 0,
					required: false,
					optional: true,
					retention: 0,
					timeout: 60,
					pipelining_requests: 2,
					enable: true
				},
				onsave: vi.fn(),
				ondelete
			}
		});
		await fireEvent.click(screen.getByText('Delete'));
		expect(screen.getByText('Yes, delete')).toBeInTheDocument();
		await fireEvent.click(screen.getByText('Yes, delete'));
		expect(ondelete).toHaveBeenCalledWith('TestSrv');
	});

	it('dismisses delete confirmation when No is clicked', async () => {
		render(ServerEditDialog, {
			props: {
				open: true,
				server: {
					name: 'TestSrv',
					host: 'news.test.com',
					port: 119,
					username: '',
					password: '',
					connections: 8,
					ssl: false,
					ssl_verify: 2,
					ssl_ciphers: '',
					priority: 0,
					required: false,
					optional: true,
					retention: 0,
					timeout: 60,
					pipelining_requests: 2,
					enable: true
				},
				onsave: vi.fn(),
				ondelete: vi.fn()
			}
		});
		await fireEvent.click(screen.getByText('Delete'));
		expect(screen.getByText('Yes, delete')).toBeInTheDocument();
		await fireEvent.click(screen.getByText('No'));
		expect(screen.queryByText('Yes, delete')).not.toBeInTheDocument();
		// Delete button should be back
		expect(screen.getByText('Delete')).toBeInTheDocument();
	});
});

describe('CategoryEditDialog', () => {
	beforeEach(() => vi.clearAllMocks());

	it('renders Add Category title when no category prop', () => {
		render(CategoryEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByText('Add Category')).toBeInTheDocument();
	});

	it('renders form fields: Category Name, Folder / Path', () => {
		render(CategoryEditDialog, {
			props: { open: true, onsave: vi.fn() }
		});
		expect(screen.getByLabelText('Category Name')).toBeInTheDocument();
		expect(screen.getByLabelText('Folder / Path')).toBeInTheDocument();
	});

	it('does not render when closed', () => {
		render(CategoryEditDialog, {
			props: { open: false, onsave: vi.fn() }
		});
		expect(screen.queryByText('Add Category')).not.toBeInTheDocument();
	});

	// pp is the cumulative 0-3 level the API defines, not a bitmask: the
	// backend rejects anything outside [0,3], and 3 means delete sources.
	it('saves a new category with the backend default level 3', async () => {
		const onsave = vi.fn();
		render(CategoryEditDialog, { props: { open: true, onsave } });
		await fireEvent.input(screen.getByLabelText('Category Name'), { target: { value: 'tv' } });
		await fireEvent.click(screen.getByText('Save'));
		expect(onsave).toHaveBeenCalledWith(expect.objectContaining({ name: 'tv', pp: 3 }));
	});

	it.each([0, 1, 2, 3])('saves the chosen level %i unchanged', async (level) => {
		const onsave = vi.fn();
		render(CategoryEditDialog, { props: { open: true, onsave } });
		await fireEvent.input(screen.getByLabelText('Category Name'), { target: { value: 'tv' } });
		await fireEvent.change(screen.getByLabelText('Post-Processing'), {
			target: { value: String(level) }
		});
		await fireEvent.click(screen.getByText('Save'));
		expect(onsave).toHaveBeenCalledWith(expect.objectContaining({ pp: level }));
	});

	it('shows an existing category at its stored level', () => {
		render(CategoryEditDialog, {
			props: {
				open: true,
				category: { name: 'tv', pp: 2, script: 'None', priority: 0, dir: '', order: 0 },
				onsave: vi.fn()
			}
		});
		expect(screen.getByLabelText('Post-Processing')).toHaveValue('2');
	});
});

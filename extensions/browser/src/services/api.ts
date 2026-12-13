import { defineService } from '@exo/messaging';
import type { ApiService } from '../worker/api';

/** Server calls for extension pages, run by the worker with the token. */
export const apiService = defineService<ApiService>('api');

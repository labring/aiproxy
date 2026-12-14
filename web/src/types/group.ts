// src/types/group.ts

// Group status constants
export const GROUP_STATUS = {
    ENABLED: 1,
    DISABLED: 2,
    INTERNAL: 3,
} as const

export type GroupStatus = typeof GROUP_STATUS[keyof typeof GROUP_STATUS]

// Re-export price types from model
import type { ModelPrice, TimeoutConfig } from './model'

// Group model config price (alias for ModelPrice)
export type GroupModelConfigPrice = ModelPrice

// Group model config
export interface GroupModelConfig {
    group_id: string
    model: string
    override_limit: boolean
    rpm: number
    tpm: number
    override_price: boolean
    price: GroupModelConfigPrice
    override_retry_times: boolean
    retry_times: number
    override_retry_budget: boolean
    retry_budget: number
    override_timeout_config: boolean
    timeout_config?: TimeoutConfig
    override_force_save_detail: boolean
    force_save_detail: boolean
    override_max_image_generation_count: boolean
    max_image_generation_count: number
    override_max_video_generation_seconds: boolean
    max_video_generation_seconds: number
    override_max_video_generation_count: boolean
    max_video_generation_count: number
    override_request_body_storage_max_size: boolean
    request_body_storage_max_size: number
    override_response_body_storage_max_size: boolean
    response_body_storage_max_size: number
    override_summary_service_tier: boolean
    summary_service_tier: boolean
    override_summary_claude_long_context: boolean
    summary_claude_long_context: boolean
}

// Group response from API
export interface Group {
    id: string
    status: GroupStatus
    // 禁用时记录的原因，重新启用后清空
    ban_reason?: string
    rpm_ratio: number
    tpm_ratio: number
    used_amount: number
    request_count: number
    available_sets: string[]
    created_at: number
    accessed_at: number
    balance_alert_enabled: boolean
    balance_alert_threshold: number
}

// Groups list response
export interface GroupsResponse {
    groups: Group[]
    total: number
}

export interface GroupConsumptionRankingQuery {
    start_timestamp?: number
    end_timestamp?: number
    timezone?: string
    page?: number
    per_page?: number
    order?: string
}

export interface GroupConsumptionRankingItem {
    rank: number
    group_id: string
    request_count: number
    used_amount: number
    input_tokens: number
    output_tokens: number
    total_tokens: number
}

export interface GroupConsumptionRankingResponse {
    items: GroupConsumptionRankingItem[]
    total: number
}

// Group create request
export interface GroupCreateRequest {
    rpm_ratio?: number
    tpm_ratio?: number
    available_sets?: string[]
    balance_alert_enabled?: boolean
    balance_alert_threshold?: number
}

// Group update request
export interface GroupUpdateRequest {
    status?: GroupStatus
    rpm_ratio?: number
    tpm_ratio?: number
    available_sets?: string[]
    balance_alert_enabled?: boolean
    balance_alert_threshold?: number
}

// Group status update request
export interface GroupStatusRequest {
    status: GroupStatus
    // 仅禁用时保存，留空则不带原因
    ban_reason?: string
}

// Group dashboard model (from /api/dashboard/:group/models)
export interface GroupDashboardModel {
    created_at?: number
    updated_at?: number
    config?: Record<string, unknown>
    model: string
    owner: string
    type: number
    rpm?: number
    tpm?: number
    price?: ModelPrice
    enabled_plugins?: string[]
    max_image_generation_count?: number
    max_video_generation_seconds?: number
    max_video_generation_count?: number
}

// Group model config save request
export interface GroupModelConfigSaveRequest {
    model: string
    override_limit?: boolean
    rpm?: number
    tpm?: number
    override_price?: boolean
    price?: Partial<GroupModelConfigPrice>
    override_retry_times?: boolean
    retry_times?: number
    override_retry_budget?: boolean
    retry_budget?: number
    override_timeout_config?: boolean
    timeout_config?: TimeoutConfig
    override_force_save_detail?: boolean
    force_save_detail?: boolean
    override_max_image_generation_count?: boolean
    max_image_generation_count?: number
    override_max_video_generation_seconds?: boolean
    max_video_generation_seconds?: number
    override_max_video_generation_count?: boolean
    max_video_generation_count?: number
    override_request_body_storage_max_size?: boolean
    request_body_storage_max_size?: number
    override_response_body_storage_max_size?: boolean
    response_body_storage_max_size?: number
    override_summary_service_tier?: boolean
    summary_service_tier?: boolean
    override_summary_claude_long_context?: boolean
    summary_claude_long_context?: boolean
}

package manager

// invalidatePersonalSubscriptions 失效订阅个人链接；资源已删除时仍由存在性校验拒绝。
func (h *Handler) invalidatePersonalSubscriptions(ids ...string) {
	if h.personalLinks == nil || len(ids) == 0 {
		return
	}
	_ = h.personalLinks.InvalidateResources(PersonalLinkKindSub, ids)
}

// invalidatePersonalCollections 失效组合稳定身份对应的个人链接。
func (h *Handler) invalidatePersonalCollections(identities ...string) {
	if h.personalLinks == nil || len(identities) == 0 {
		return
	}
	resources := make([]string, 0, len(identities))
	for _, identity := range identities {
		if personalLinkGroupID.MatchString(identity) {
			resources = append(resources, personalLinkCollectionResource(identity))
		}
	}
	if len(resources) > 0 {
		_ = h.personalLinks.InvalidateResources(PersonalLinkKindCol, resources)
	}
}

// personalStaleSubscriptionIDs 返回当前已无对应订阅的陈旧绑定资源键。
func (h *Handler) personalStaleSubscriptionIDs() []string {
	if h.personalLinks == nil {
		return nil
	}
	keys, err := h.personalLinks.ResourceKeys(PersonalLinkKindSub)
	if err != nil {
		return nil
	}
	var stale []string
	for _, id := range keys {
		if _, err := h.store.Meta("subscriptions", id); err != nil {
			stale = append(stale, id)
		}
	}
	return stale
}

// restorePersonalInvalidation 合并恢复导致移除与恢复前陈旧绑定，避免删除后经恢复复活。
func (h *Handler) restorePersonalInvalidation(stale, removed []string) {
	ids := append(append([]string(nil), stale...), removed...)
	h.invalidatePersonalSubscriptions(ids...)
}

package plugin

// safeHook executes a plugin handler and isolates panics.
// Plugins are in-process code; once a panic occurs it tears up the whole request along the gateway request goroutine, so it is uniformly recovered here.
func safeHook(handler HookHandler, ctx *PluginContext) (result *BlockingResult) {
	defer func() {
		if recover() != nil {
			result = nil
		}
	}()
	return handler(ctx)
}

// EmitHook emits a non-blocking event (fire-and-forget).
// A handler error does not interrupt other handlers.
func (r *Registry) EmitHook(event HookEvent, ctx *PluginContext) {
	r.mu.RLock()
	list := r.hookMap[event]
	r.mu.RUnlock()

	for _, reg := range list {
		if r.rateLimiter.IsRateLimited(reg.PluginName) {
			continue
		}
		// Non-blocking hooks ignore the return value
		safeHook(reg.Handler, ctx)
	}
}

// EmitHookBlocking emits a blocking event with chained body/metadata propagation.
// It returns the first blocked result, or the merged body/metadata.
func (r *Registry) EmitHookBlocking(event HookEvent, ctx *PluginContext) *BlockingResult {
	r.mu.RLock()
	list := r.hookMap[event]
	r.mu.RUnlock()

	var mergedBody interface{}
	var mergedMetadata map[string]interface{}

	if ctx != nil {
		mergedBody = ctx.Body
		mergedMetadata = ctx.Metadata
	}

	for _, reg := range list {
		if r.rateLimiter.IsRateLimited(reg.PluginName) {
			continue
		}

		// Chained propagation: each handler sees the body/metadata modified by the previous handler
		currentCtx := &PluginContext{
			RequestID:  ctx.RequestID,
			Body:       mergedBody,
			Model:      ctx.Model,
			Provider:   ctx.Provider,
			APIKeyInfo: ctx.APIKeyInfo,
			Metadata:   mergedMetadata,
		}

		result := safeHook(reg.Handler, currentCtx)
		if result == nil {
			continue
		}

		// Merge body
		if result.Body != nil {
			mergedBody = result.Body
		}

		// Merge metadata
		if result.Metadata != nil {
			if mergedMetadata == nil {
				mergedMetadata = make(map[string]interface{})
			}
			for k, v := range result.Metadata {
				mergedMetadata[k] = v
			}
		}

		// If blocked, return immediately
		if result.Blocked {
			return &BlockingResult{
				Blocked:  true,
				Response: result.Response,
				Body:     mergedBody,
				Metadata: mergedMetadata,
			}
		}
	}

	return &BlockingResult{
		Body:     mergedBody,
		Metadata: mergedMetadata,
	}
}

// RunOnRequest runs the onRequest hook (blocking).
func (r *Registry) RunOnRequest(ctx *PluginContext) *BlockingResult {
	return r.EmitHookBlocking(HookOnRequest, ctx)
}

// RunOnResponse runs the onResponse hook (chained response modification).
func (r *Registry) RunOnResponse(ctx *PluginContext, response interface{}) interface{} {
	r.mu.RLock()
	list := r.hookMap[HookOnResponse]
	r.mu.RUnlock()

	currentResponse := response

	for _, reg := range list {
		if r.rateLimiter.IsRateLimited(reg.PluginName) {
			continue
		}

		currentCtx := &PluginContext{
			RequestID:  ctx.RequestID,
			Body:       ctx.Body,
			Model:      ctx.Model,
			Provider:   ctx.Provider,
			APIKeyInfo: ctx.APIKeyInfo,
			Metadata:   ctx.Metadata,
		}

		result := safeHook(reg.Handler, currentCtx)
		if result != nil && result.Response != nil {
			currentResponse = result.Response
		}
	}

	return currentResponse
}

// RunOnError runs the onError hook (fire-and-forget).
func (r *Registry) RunOnError(ctx *PluginContext) {
	r.EmitHook(HookOnError, ctx)
}

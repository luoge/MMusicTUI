package music

import "fmt"

// Registry 保存所有可用平台。UI 只通过它取 Provider，
// 因此新增平台不需要改动界面代码。
type Registry struct {
	providers map[Source]Provider
	order     []Source
}

// NewRegistry 创建一个空的平台注册表。
func NewRegistry() *Registry {
	return &Registry{providers: make(map[Source]Provider)}
}

// Register 注册一个平台实现；注册顺序同时决定平台选择器里的显示顺序。
func (r *Registry) Register(p Provider) error {
	if p == nil {
		return fmt.Errorf("nil provider")
	}
	if _, exists := r.providers[p.Source()]; exists {
		return fmt.Errorf("provider %q already registered", p.Source())
	}
	r.providers[p.Source()] = p
	r.order = append(r.order, p.Source())
	return nil
}

// Get 按平台标识取出对应实现。
func (r *Registry) Get(source Source) (Provider, bool) {
	p, ok := r.providers[source]
	return p, ok
}

// All 按注册顺序返回所有平台，供登录弹窗与平台切换使用。
func (r *Registry) All() []Provider {
	out := make([]Provider, 0, len(r.order))
	for _, source := range r.order {
		out = append(out, r.providers[source])
	}
	return out
}

// Default 返回第一个注册的平台，作为没有历史偏好时的默认值。
func (r *Registry) Default() (Provider, error) {
	if len(r.order) == 0 {
		return nil, fmt.Errorf("no music providers registered")
	}
	return r.providers[r.order[0]], nil
}

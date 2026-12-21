package spec

import (
	"errors"
	"strings"
)

const AppGroupPrefix = "@group:"

func (s RunSpec) validateAppGroups() error {
	if len(s.AppGroups) > MaxAppGroups {
		return errors.New("应用分组数量超过限制")
	}
	seen := make(map[string]bool, len(s.AppGroups))
	for _, group := range s.AppGroups {
		if seen[group.ID] {
			return errors.New("应用分组标识重复")
		}
		seen[group.ID] = true
		if err := validateAppGroup(group); err != nil {
			return err
		}
	}
	return nil
}

func validateAppGroup(group AppGroup) error {
	if !validID(group.ID) || !validLabel(group.Name) {
		return errors.New("应用分组标识或名称无效")
	}
	if len(group.Apps) > MaxRuleItems {
		return errors.New("应用分组成员数量超过限制")
	}
	for _, app := range group.Apps {
		if strings.HasPrefix(app, "@") || !validRuleApp(app) {
			return errors.New("应用分组成员无效，不能引用其它分组")
		}
	}
	return nil
}

// ExpandApps validates and expands group references for process matching only.
// Members retain rule OR semantics; duplicates cannot multiply compiled patterns.
func (s RunSpec) ExpandApps(apps []string) ([]string, error) {
	if len(apps) > MaxRuleItems || len(s.AppGroups) > MaxAppGroups {
		return nil, errors.New("应用条件或分组数量超过限制")
	}
	groups := make(map[string][]AppGroup, len(s.AppGroups))
	for _, group := range s.AppGroups {
		groups[group.ID] = append(groups[group.ID], group)
	}
	return expandApps(apps, groups, false)
}

func expandApps(apps []string, groups map[string][]AppGroup, groupsValidated bool) ([]string, error) {
	result := make([]string, 0, len(apps))
	seen := make(map[string]bool, len(apps))
	for _, app := range apps {
		members := []string{app}
		if strings.HasPrefix(app, "@") {
			var err error
			members, err = indexedAppGroupMembers(app, groups, groupsValidated)
			if err != nil {
				return nil, err
			}
		} else if !validRuleApp(app) {
			return nil, errors.New("规则应用条件无效")
		}
		for _, member := range members {
			if !seen[member] {
				if len(result) >= MaxExpandedRuleApps {
					return nil, errors.New("单条规则展开后的应用条件超过限制")
				}
				result = append(result, member)
				seen[member] = true
			}
		}
	}
	return result, nil
}

func indexedAppGroupMembers(reference string, groups map[string][]AppGroup, groupsValidated bool) ([]string, error) {
	id, found := strings.CutPrefix(reference, AppGroupPrefix)
	if !found || !validID(id) {
		return nil, errors.New("应用分组引用格式无效")
	}
	groupList := groups[id]
	if len(groupList) == 0 {
		return nil, errors.New("引用的应用分组不存在")
	}
	if len(groupList) != 1 {
		return nil, errors.New("引用的应用分组为空或无效")
	}
	group := groupList[0]
	if len(group.Apps) == 0 || (!groupsValidated && validateAppGroup(group) != nil) {
		return nil, errors.New("引用的应用分组为空或无效")
	}
	return group.Apps, nil
}

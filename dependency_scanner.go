package main

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

const frontendDependencyPrefix = "BOOT-INF/classes/static/packages/extension/"

type AppDependency struct {
	Type    string
	Name    string
	Version *string
	AppName string
}

type DependencyScanner struct {
	filter BackendDependencyFilter
}

func NewDependencyScanner(filter BackendDependencyFilter) *DependencyScanner {
	return &DependencyScanner{filter: filter}
}

func (s *DependencyScanner) ScanJar(jarPath, appName string) ([]AppDependency, error) {
	reader, err := zip.OpenReader(jarPath)
	if err != nil {
		return nil, fmt.Errorf("打开 JAR 失败: %w", err)
	}
	defer reader.Close()

	frontend := scanFrontendDependencies(reader.File, appName)
	backend, err := s.scanBackendDependencies(reader.File, appName)
	if err != nil {
		return nil, err
	}
	dependencies := append(frontend, backend...)
	dependencies = deduplicateDependencies(dependencies)
	sort.Slice(dependencies, func(i, j int) bool {
		if dependencies[i].Type != dependencies[j].Type {
			return dependencies[i].Type < dependencies[j].Type
		}
		if dependencies[i].Name != dependencies[j].Name {
			return dependencies[i].Name < dependencies[j].Name
		}
		return dependencyVersionValue(dependencies[i].Version) < dependencyVersionValue(dependencies[j].Version)
	})
	return dependencies, nil
}

func scanFrontendDependencies(files []*zip.File, appName string) []AppDependency {
	found := make(map[string]AppDependency)
	for _, file := range files {
		if !strings.HasPrefix(file.Name, frontendDependencyPrefix) {
			continue
		}
		remainder := strings.TrimPrefix(file.Name, frontendDependencyPrefix)
		entryName := strings.SplitN(remainder, "/", 2)[0]
		if entryName == "" {
			continue
		}
		separator := strings.LastIndex(entryName, "@")
		if separator <= 0 || separator == len(entryName)-1 {
			continue
		}
		name := entryName[:separator]
		version := entryName[separator+1:]
		key := name + "\x00" + version
		found[key] = AppDependency{Type: "frontend", Name: name, Version: stringPointer(version), AppName: appName}
	}

	dependencies := make([]AppDependency, 0, len(found))
	for _, dependency := range found {
		dependencies = append(dependencies, dependency)
	}
	return dependencies
}

func (s *DependencyScanner) scanBackendDependencies(files []*zip.File, appName string) ([]AppDependency, error) {
	type pomCandidate struct {
		file    *zip.File
		project mavenProject
	}
	var candidates []pomCandidate
	for _, file := range files {
		if !isTopLevelMavenPOM(file.Name) {
			continue
		}
		project, err := readMavenProject(file)
		if err != nil {
			return nil, fmt.Errorf("解析 %s 失败: %w", file.Name, err)
		}
		candidates = append(candidates, pomCandidate{file: file, project: project})
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("JAR 中未找到 META-INF/maven/*/*/pom.xml")
	}

	selected := -1
	for index, candidate := range candidates {
		if strings.EqualFold(candidate.project.ArtifactID, appName) {
			if selected != -1 {
				return nil, fmt.Errorf("JAR 中存在多个与应用 %s 匹配的 Maven POM", appName)
			}
			selected = index
		}
	}
	if selected == -1 {
		if len(candidates) != 1 {
			return nil, fmt.Errorf("JAR 中存在 %d 个 Maven POM，无法确定应用主 POM", len(candidates))
		}
		selected = 0
	}

	project := candidates[selected].project
	properties := project.Properties.Values
	properties["project.groupId"] = firstNonEmpty(project.GroupID, project.Parent.GroupID)
	properties["project.artifactId"] = project.ArtifactID
	properties["project.version"] = firstNonEmpty(project.Version, project.Parent.Version)
	properties["pom.groupId"] = properties["project.groupId"]
	properties["pom.artifactId"] = properties["project.artifactId"]
	properties["pom.version"] = properties["project.version"]

	var dependencies []AppDependency
	for _, dependency := range project.Dependencies {
		if shouldSkipMavenDependency(dependency) {
			continue
		}
		groupID := resolveMavenValue(strings.TrimSpace(dependency.GroupID), properties, 0)
		artifactID := resolveMavenValue(strings.TrimSpace(dependency.ArtifactID), properties, 0)
		if groupID == "" || artifactID == "" || s.isExcludedBackendDependency(groupID, artifactID) {
			continue
		}
		versionValue := resolveMavenValue(strings.TrimSpace(dependency.Version), properties, 0)
		var version *string
		if versionValue != "" && !strings.Contains(versionValue, "${") {
			version = stringPointer(versionValue)
		}
		dependencies = append(dependencies, AppDependency{
			Type:    "back",
			Name:    groupID + ":" + artifactID,
			Version: version,
			AppName: appName,
		})
	}
	return dependencies, nil
}

func isTopLevelMavenPOM(name string) bool {
	if !strings.HasPrefix(name, "META-INF/maven/") || path.Base(name) != "pom.xml" {
		return false
	}
	parts := strings.Split(name, "/")
	return len(parts) == 5 && parts[0] == "META-INF" && parts[1] == "maven"
}

func readMavenProject(file *zip.File) (mavenProject, error) {
	reader, err := file.Open()
	if err != nil {
		return mavenProject{}, err
	}
	defer reader.Close()
	limited := io.LimitReader(reader, 4*1024*1024)
	var project mavenProject
	if err := xml.NewDecoder(limited).Decode(&project); err != nil {
		return mavenProject{}, err
	}
	if project.Properties.Values == nil {
		project.Properties.Values = make(map[string]string)
	}
	return project, nil
}

type mavenProject struct {
	GroupID      string            `xml:"groupId"`
	ArtifactID   string            `xml:"artifactId"`
	Version      string            `xml:"version"`
	Parent       mavenParent       `xml:"parent"`
	Properties   mavenProperties   `xml:"properties"`
	Dependencies []mavenDependency `xml:"dependencies>dependency"`
}

type mavenParent struct {
	GroupID string `xml:"groupId"`
	Version string `xml:"version"`
}

type mavenDependency struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
	Scope      string `xml:"scope"`
	Optional   string `xml:"optional"`
}

type mavenProperties struct {
	Values map[string]string
}

func (properties *mavenProperties) UnmarshalXML(decoder *xml.Decoder, start xml.StartElement) error {
	properties.Values = make(map[string]string)
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch value := token.(type) {
		case xml.StartElement:
			var propertyValue string
			if err := decoder.DecodeElement(&propertyValue, &value); err != nil {
				return err
			}
			properties.Values[value.Name.Local] = strings.TrimSpace(propertyValue)
		case xml.EndElement:
			if value.Name == start.Name {
				return nil
			}
		}
	}
}

func shouldSkipMavenDependency(dependency mavenDependency) bool {
	scope := strings.ToLower(strings.TrimSpace(dependency.Scope))
	if scope == "test" || scope == "provided" || scope == "import" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(dependency.Optional), "true")
}

func (s *DependencyScanner) isExcludedBackendDependency(groupID, artifactID string) bool {
	coordinate := strings.ToLower(groupID + ":" + artifactID)
	artifact := strings.ToLower(artifactID)
	if dependencyRuleMatches(s.filter.IncludeArtifacts, coordinate, artifact) {
		return false
	}
	if dependencyRuleMatches(s.filter.ExcludeArtifacts, coordinate, artifact) {
		return true
	}

	group := strings.ToLower(groupID)
	for _, prefix := range append(defaultExcludedGroupPrefixes(), s.filter.ExcludeGroupPrefixes...) {
		prefix = strings.ToLower(strings.TrimSpace(prefix))
		if prefix != "" && (group == prefix || strings.HasPrefix(group, prefix+".")) {
			return true
		}
	}
	return dependencyRuleMatches(defaultExcludedArtifacts(), coordinate, artifact)
}

func dependencyRuleMatches(rules []string, coordinate, artifact string) bool {
	for _, rule := range rules {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule != "" && (rule == coordinate || rule == artifact) {
			return true
		}
	}
	return false
}

func defaultExcludedGroupPrefixes() []string {
	return []string{
		"org.springframework", "org.slf4j", "ch.qos.logback", "org.apache.logging.log4j",
		"com.fasterxml.jackson", "com.google.gson", "org.json", "com.zaxxer", "org.mybatis",
		"org.hibernate", "com.h2database", "org.liquibase", "org.flywaydb", "io.micrometer",
		"javax.annotation", "jakarta.annotation", "jakarta.validation", "org.apache.commons",
		"commons-io", "com.google.guava", "com.squareup.okhttp3", "com.github.rholder", "mysql",
		"org.postgresql", "com.oracle.database", "com.ibm.db2", "com.dameng",
	}
}

func defaultExcludedArtifacts() []string {
	return []string{
		"log4j2appender", "nasljava-tools", "nasljava-definition", "StringUtils", "devTools",
		"aws-java-sdk-core",
	}
}

func resolveMavenValue(value string, properties map[string]string, depth int) string {
	if value == "" || depth >= 10 {
		return value
	}
	start := strings.Index(value, "${")
	if start == -1 {
		return value
	}
	endOffset := strings.Index(value[start+2:], "}")
	if endOffset == -1 {
		return value
	}
	end := start + 2 + endOffset
	key := value[start+2 : end]
	replacement, exists := properties[key]
	if !exists {
		return value
	}
	resolved := value[:start] + replacement + value[end+1:]
	return resolveMavenValue(resolved, properties, depth+1)
}

func deduplicateDependencies(dependencies []AppDependency) []AppDependency {
	seen := make(map[string]struct{})
	result := make([]AppDependency, 0, len(dependencies))
	for _, dependency := range dependencies {
		key := dependency.Type + "\x00" + dependency.Name + "\x00" + dependencyVersionValue(dependency.Version)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, dependency)
	}
	return result
}

func dependencyVersionValue(version *string) string {
	if version == nil {
		return ""
	}
	return *version
}

func stringPointer(value string) *string {
	return &value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

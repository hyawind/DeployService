package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestDependencyScannerScanJar(t *testing.T) {
	jarPath := filepath.Join(t.TempDir(), "ams.jar")
	file, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entries := map[string]string{
		"BOOT-INF/classes/static/packages/extension/cw_office_sdk@1.0.3/dist/index.js": "",
		"BOOT-INF/classes/static/packages/extension/process_widget@2.1.0/index.js":     "",
		"META-INF/maven/com.example/ams/pom.xml": `
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>com.example</groupId><artifactId>ams</artifactId><version>1.0.0</version>
  <properties><poi.version>4.1.2</poi.version></properties>
  <dependencies>
    <dependency><groupId>org.apache.poi</groupId><artifactId>poi-ooxml</artifactId><version>${poi.version}</version></dependency>
    <dependency><groupId>com.example.business</groupId><artifactId>course-api</artifactId><version>2.0.0</version></dependency>
    <dependency><groupId>org.springframework.boot</groupId><artifactId>spring-boot-starter-web</artifactId></dependency>
    <dependency><groupId>com.fasterxml.jackson.core</groupId><artifactId>jackson-databind</artifactId></dependency>
    <dependency><groupId>com.example</groupId><artifactId>test-helper</artifactId><version>1</version><scope>test</scope></dependency>
    <dependency><groupId>com.example</groupId><artifactId>optional-helper</artifactId><version>1</version><optional>true</optional></dependency>
  </dependencies>
  <profiles><profile><id>all</id><dependencies>
    <dependency><groupId>com.example</groupId><artifactId>profile-only</artifactId><version>1</version></dependency>
  </dependencies></profile></profiles>
</project>`,
	}
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	dependencies, err := NewDependencyScanner(BackendDependencyFilter{}).ScanJar(jarPath, "ams")
	if err != nil {
		t.Fatal(err)
	}
	actual := make(map[string]string)
	for _, dependency := range dependencies {
		actual[dependency.Type+":"+dependency.Name] = dependencyVersionValue(dependency.Version)
	}
	expected := map[string]string{
		"frontend:cw_office_sdk":               "1.0.3",
		"frontend:process_widget":              "2.1.0",
		"back:org.apache.poi:poi-ooxml":        "4.1.2",
		"back:com.example.business:course-api": "2.0.0",
	}
	if len(actual) != len(expected) {
		t.Fatalf("依赖数量不匹配: got=%v want=%v", actual, expected)
	}
	for key, version := range expected {
		if actual[key] != version {
			t.Errorf("依赖 %s 版本错误: got=%q want=%q", key, actual[key], version)
		}
	}
}

func TestBackendFilterExplicitIncludeOverridesDefaultExclusion(t *testing.T) {
	scanner := NewDependencyScanner(BackendDependencyFilter{IncludeArtifacts: []string{"okhttp"}})
	if scanner.isExcludedBackendDependency("com.squareup.okhttp3", "okhttp") {
		t.Fatal("显式包含规则应覆盖默认排除规则")
	}
}

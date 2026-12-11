package core

import "testing"

// classNameCases are AppTest's classNameProvider rows: class, type, suffix
// and the full name expected ("" when nothing resolves). The registry
// holds exactly the expected name, so a lookup in the wrong namespace
// finds nothing.
var classNameCases = []struct{ class, typ, suffix, want string }{
	{"Does", "Not", "Exist", ""},
	{"Exists", "In", "App", `TestApp\In\ExistsApp`},
	{"Also/Exists", "In", "App", `TestApp\In\Also\ExistsApp`},
	{"Also", "Exists/In", "App", `TestApp\Exists\In\AlsoApp`},
	{"Also", "Exists/In/Subfolder", "App", `TestApp\Exists\In\Subfolder\AlsoApp`},
	{"No", "Suffix", "", `TestApp\Suffix\No`},
	{"MyPlugin.Exists", "In", "Suffix", `MyPlugin\In\ExistsSuffix`},
	{"MyPlugin.Also/Exists", "In", "Suffix", `MyPlugin\In\Also\ExistsSuffix`},
	{"MyPlugin.Also", "Exists/In", "Suffix", `MyPlugin\Exists\In\AlsoSuffix`},
	{"MyPlugin.Also", "Exists/In/Subfolder", "Suffix", `MyPlugin\Exists\In\Subfolder\AlsoSuffix`},
	{"MyPlugin.No", "Suffix", "", `MyPlugin\Suffix\No`},
	{"Vend/MPlugin.Exists", "In", "Suffix", `Vend\MPlugin\In\ExistsSuffix`},
	{"Vend/MPlugin.Also/Exists", "In", "Suffix", `Vend\MPlugin\In\Also\ExistsSuffix`},
	{"Vend/MPlugin.Also", "Exists/In", "Suffix", `Vend\MPlugin\Exists\In\AlsoSuffix`},
	{"Vend/MPlugin.Also", "Exists/In/Subfolder", "Suffix", `Vend\MPlugin\Exists\In\Subfolder\AlsoSuffix`},
	{"Vend/MPlugin.No", "Suffix", "", `Vend\MPlugin\Suffix\No`},
	{"Exists", "In", "Cake", `Cake\In\ExistsCake`},
	{"Also/Exists", "In", "Cake", `Cake\In\Also\ExistsCake`},
	{"Also", "Exists/In", "Cake", `Cake\Exists\In\AlsoCake`},
	{"Also", "Exists/In/Subfolder", "Cake", `Cake\Exists\In\Subfolder\AlsoCake`},
	{"No", "Suffix", "", `Cake\Suffix\No`},
	{"App", "Core", "Suffix", ""},
	{"Auth", "Controller/Component", "", ""},
	{"Unknown", "Controller", "Controller", ""},
	{"App", "Core", "", `Cake\Core\App`},
	{"Auth", "Controller/Component", "Component", `Cake\Controller\Component\AuthComponent`},
	{"File", "Cache/Engine", "Engine", `Cake\Cache\Engine\FileEngine`},
	{"Command", "Shell/Task", "Task", `Cake\Shell\Task\CommandTask`},
	{"Upgrade/Locations", "Shell/Task", "Task", `Cake\Shell\Task\Upgrade\LocationsTask`},
	{"Pages", "Controller", "Controller", `TestApp\Controller\PagesController`},
}

func registryOf(names ...string) func(string) bool {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return func(name string) bool { return set[name] }
}

// Ports: Core/AppTest::testClassName
// Registries resolve the names templates and configuration use: the
// application's namespace wins, plugins never fall back to the core.
func TestClassNamesClassName(t *testing.T) {
	for _, tc := range classNameCases {
		c := ClassNames{Namespace: "TestApp", Exists: registryOf(tc.want)}
		got, ok := c.ClassName(tc.class, tc.typ, tc.suffix)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("ClassName(%q, %q, %q) = %q, %v; want %q", tc.class, tc.typ, tc.suffix, got, ok, tc.want)
		}
	}
	// A name in the application's namespace shadows the core's.
	c := ClassNames{Namespace: "TestApp", Exists: registryOf(`TestApp\View\AppView`, `Cake\View\AppView`)}
	if got, _ := c.ClassName("App", "View", "View"); got != `TestApp\View\AppView` {
		t.Errorf("shadowing: got %q", got)
	}
	// A plugin name is not looked up in the core.
	c = ClassNames{Namespace: "TestApp", Exists: registryOf(`Cake\View\AppView`)}
	if got, ok := c.ClassName("Blog.App", "View", "View"); ok {
		t.Errorf("plugin fell back to the core: %q", got)
	}
}

// Ports: Core/AppTest::testClassNameWithFqcn, Core/AppTest::testClassNameWithAppNamespaceUnset
// A full name is checked as it is, and without an application namespace
// short names still resolve to the core's types.
func TestClassNamesFullAndUnsetNamespace(t *testing.T) {
	c := ClassNames{Namespace: "TestApp", Exists: registryOf(`Cake\TestSuite\TestCase`)}
	if got, ok := c.ClassName(`Cake\TestSuite\TestCase`, "", ""); !ok || got != `Cake\TestSuite\TestCase` {
		t.Errorf("full name: %q, %v", got, ok)
	}
	if got, ok := c.ClassName(`\Foo`, "", ""); ok {
		t.Errorf(`\Foo resolved to %q`, got)
	}
	c = ClassNames{Exists: registryOf(`Cake\Database\Driver\Mysql`)}
	if got, ok := c.ClassName("Mysql", "Database/Driver", ""); !ok || got != `Cake\Database\Driver\Mysql` {
		t.Errorf("unset namespace: %q, %v", got, ok)
	}
}

// Ports: Core/AppTest::testShortName
// ShortName gives back the name ClassName takes, so a resolved type can be
// named in messages, paths and configuration.
func TestClassNamesShortName(t *testing.T) {
	cases := []struct{ class, typ, suffix, want string }{
		{`TestApp\In\ExistsApp`, "In", "App", "Exists"},
		{`TestApp\In\Also\ExistsApp`, "In", "App", "Also/Exists"},
		{`TestApp\Exists\In\AlsoApp`, "Exists/In", "App", "Also"},
		{`TestApp\Exists\In\Subfolder\AlsoApp`, "Exists/In/Subfolder", "App", "Also"},
		{`TestApp\Suffix\No`, "Suffix", "", "No"},
		{`MyPlugin\In\ExistsSuffix`, "In", "Suffix", "MyPlugin.Exists"},
		{`MyPlugin\In\Also\ExistsSuffix`, "In", "Suffix", "MyPlugin.Also/Exists"},
		{`MyPlugin\Exists\In\AlsoSuffix`, "Exists/In", "Suffix", "MyPlugin.Also"},
		{`MyPlugin\Exists\In\Subfolder\AlsoSuffix`, "Exists/In/Subfolder", "Suffix", "MyPlugin.Also"},
		{`MyPlugin\Suffix\No`, "Suffix", "", "MyPlugin.No"},
		{`Vend\MPlugin\In\ExistsSuffix`, "In", "Suffix", "Vend/MPlugin.Exists"},
		{`Vend\MPlugin\In\Also\ExistsSuffix`, "In", "Suffix", "Vend/MPlugin.Also/Exists"},
		{`Vend\MPlugin\Exists\In\AlsoSuffix`, "Exists/In", "Suffix", "Vend/MPlugin.Also"},
		{`Vend\MPlugin\Exists\In\Subfolder\AlsoSuffix`, "Exists/In/Subfolder", "Suffix", "Vend/MPlugin.Also"},
		{`Vend\MPlugin\Suffix\No`, "Suffix", "", "Vend/MPlugin.No"},
		{`Cake\In\ExistsCake`, "In", "Cake", "Exists"},
		{`Cake\In\Also\ExistsCake`, "In", "Cake", "Also/Exists"},
		{`Cake\Exists\In\AlsoCake`, "Exists/In", "Cake", "Also"},
		{`Cake\Exists\In\Subfolder\AlsoCake`, "Exists/In/Subfolder", "Cake", "Also"},
		{`Cake\Suffix\No`, "Suffix", "", "No"},
		{`Muffin\Webservice\Webservice\EndpointWebservice`, "Webservice", "Webservice", "Muffin/Webservice.Endpoint"},
		{`Cake\Core\App`, "Core", "", "App"},
		{`Cake\Controller\Component\AuthComponent`, "Controller/Component", "Component", "Auth"},
		{`Cake\Cache\Engine\FileEngine`, "Cache/Engine", "Engine", "File"},
		{`Cake\Shell\Task\CommandTask`, "Shell/Task", "Task", "Command"},
		{`Cake\Shell\Task\Upgrade\LocationsTask`, "Shell/Task", "Task", "Upgrade/Locations"},
		{`TestApp\Controller\PagesController`, "Controller", "Controller", "Pages"},
		// Not of the type: returned with slashes.
		{`TestApp\Model\Post`, "Controller", "Controller", "TestApp/Model/Post"},
	}
	c := ClassNames{Namespace: "TestApp"}
	for _, tc := range cases {
		if got := c.ShortName(tc.class, tc.typ, tc.suffix); got != tc.want {
			t.Errorf("ShortName(%q, %q, %q) = %q, want %q", tc.class, tc.typ, tc.suffix, got, tc.want)
		}
	}
}

// Ports: Core/AppTest::testShortNameWithNestedAppNamespace, Core/AppTest::testShortNameWithAppNamespaceUnset
// A nested application namespace is still the application's, and without
// one core names stay unprefixed.
func TestClassNamesShortNameNamespaces(t *testing.T) {
	c := ClassNames{Namespace: "TestApp/Nested"}
	if got := c.ShortName("TestApp/Nested/Controller/PagesController", "Controller", "Controller"); got != "Pages" {
		t.Errorf("nested: %q", got)
	}
	c = ClassNames{Namespace: `TestApp\Nested`}
	if got := c.ShortName(`TestApp\Nested\Controller\PagesController`, "Controller", "Controller"); got != "Pages" {
		t.Errorf("nested with backslashes: %q", got)
	}
	if got := (ClassNames{}).ShortName(`Cake\Database\Driver\Mysql`, "Database/Driver", ""); got != "Mysql" {
		t.Errorf("unset namespace: %q", got)
	}
}

import { WorkbenchLayout } from './components/shell';
import { WorkbenchProvider } from './store/WorkbenchContext';

export function App() {
  return (
    <WorkbenchProvider>
      <WorkbenchLayout />
    </WorkbenchProvider>
  );
}
